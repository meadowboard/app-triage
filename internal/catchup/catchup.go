// Package catchup triages the items whose webhook deliveries the app
// missed. The server stops retrying a delivery after a while (see
// specs/webhooks.md in meadowboard/server), so an app that was down or
// unreachable for longer would never see those items. The catch-up feed
// reads the event log through the pull feed (GET /v1/sync/events) and
// triages every new item that no webhook reported.
package catchup

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/meadowboard/sdk-go/events"
	"github.com/meadowboard/sdk-go/meadowboard"
	"github.com/meadowboard/sdk-go/meadowboard/gen"
)

// DefaultInterval is how often the feed looks for new events once it has
// caught up.
const DefaultInterval = time.Minute

// saveEvery bounds how often the cursor is written while events stream
// in. Losing a few seconds of progress only means triaging a few items
// again, which proposes nothing new.
const saveEvery = 5 * time.Second

// ErrNoProjects means the app can see no project yet, so there is
// nothing to triage and no snapshot to start the feed from.
var ErrNoProjects = errors.New("catchup: the app can see no project")

// Cursor stores the position in the event log across restarts.
type Cursor interface {
	// Load returns the stored seq, or ok false when there is none.
	Load() (seq int64, ok bool, err error)
	// Save stores seq.
	Save(seq int64) error
}

// Runner reads the event feed and triages new items.
type Runner struct {
	// Client is the API client, authenticated as the app. Required.
	Client *meadowboard.Client
	// Triage triages an item before it returns. Required. It is called
	// for every item.created event; it skips items a webhook reported.
	Triage func(ctx context.Context, itemID uuid.UUID)
	// Cursor stores the position across restarts. Without it the feed
	// starts at the newest event on every start, so it only catches up
	// on deliveries missed while the app was running.
	Cursor Cursor
	// Interval is how often to poll once caught up, and how long to wait
	// after a failure. Defaults to DefaultInterval.
	Interval time.Duration
	// Head returns the seq of the newest event. Defaults to SnapshotHead.
	Head func(ctx context.Context) (int64, error)
	Log  *slog.Logger
	// Now returns the current time. Defaults to time.Now.
	Now func() time.Time

	saveEvery time.Duration // overridden in tests
}

// Run reads the feed until ctx ends. It never gives up: failures are
// logged and retried after Interval.
func (r *Runner) Run(ctx context.Context) error {
	if r.Client == nil || r.Triage == nil {
		return errors.New("catchup: Runner.Client and Runner.Triage are required")
	}
	interval := r.Interval
	if interval <= 0 {
		interval = DefaultInterval
	}
	head := r.Head
	if head == nil {
		head = func(ctx context.Context) (int64, error) { return SnapshotHead(ctx, r.Client) }
	}
	now := r.Now
	if now == nil {
		now = time.Now
	}

	after, ok := int64(0), false
	if r.Cursor != nil {
		var err error
		after, ok, err = r.Cursor.Load()
		if err != nil {
			r.Log.Warn("catch-up: can't read the stored position, starting at the newest event", "error", err)
			ok = false
		}
	}
	for {
		if !ok {
			seq, err := head(ctx)
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err != nil {
				if !errors.Is(err, ErrNoProjects) {
					r.Log.Error("catch-up: can't find the newest event", "error", err)
				}
				if err := sleep(ctx, interval); err != nil {
					return err
				}
				continue
			}
			after, ok = seq, true
			r.save(after)
			r.Log.Info("catch-up: starting at the newest event", "seq", after)
		}

		every := r.saveEvery
		if every == 0 {
			every = saveEvery
		}
		var saved time.Time
		feed := &events.Feed{
			Client:       r.Client,
			After:        after,
			PollInterval: interval,
			MaxBackoff:   interval,
			Checkpoint: func(_ context.Context, seq int64) error {
				if t := now(); t.Sub(saved) >= every {
					saved = t
					r.save(seq)
				}
				return nil
			},
		}
		err := feed.Run(ctx, r.handle)
		after = feed.Cursor()
		r.save(after)
		switch {
		case ctx.Err() != nil:
			return ctx.Err()
		case errors.Is(err, events.ErrCursorTooOld):
			// The log no longer holds the events after the cursor: the app
			// was away for longer than the server's replay window.
			r.Log.Warn("catch-up: the app was away longer than the server keeps events; items created meanwhile are not triaged", "seq", after)
			ok = false
		default:
			r.Log.Error("catch-up: reading the event feed failed", "error", err)
			if err := sleep(ctx, interval); err != nil {
				return err
			}
		}
	}
}

func (r *Runner) save(seq int64) {
	if r.Cursor == nil {
		return
	}
	if err := r.Cursor.Save(seq); err != nil {
		r.Log.Error("catch-up: can't store the position", "seq", seq, "error", err)
	}
}

// handle triages the item of an item.created event. Other events need
// nothing, as for webhooks.
func (r *Runner) handle(ctx context.Context, ev events.Event) error {
	if ev.Type != "item.created" {
		return nil
	}
	p, err := events.DecodePayload(ev)
	created, isCreated := p.(*gen.ItemCreatedPayload)
	if err != nil || !isCreated {
		// Can't happen with a server that follows the specs. Skip it
		// rather than stop the feed for good.
		r.Log.Warn("catch-up: unreadable item.created event", "seq", ev.Seq, "error", err)
		return nil
	}
	r.Triage(ctx, created.Item.Id)
	return ctx.Err()
}

// SnapshotHead returns the seq of the newest event. It takes a sync
// snapshot of one project the app can see, as specs/events.md (Pull feed)
// suggests for apps.
func SnapshotHead(ctx context.Context, client *meadowboard.Client) (int64, error) {
	limit := 1
	projects, err := client.ListProjectsWithResponse(ctx, &gen.ListProjectsParams{Limit: &limit})
	if err == nil {
		err = meadowboard.CheckResponse(projects.HTTPResponse, projects.Body)
	}
	if err != nil {
		return 0, err
	}
	if projects.JSON200 == nil {
		return 0, fmt.Errorf("list projects: unexpected response %s", projects.Status())
	}
	if len(projects.JSON200.Projects) == 0 {
		return 0, ErrNoProjects
	}
	snap, err := client.SyncSnapshotWithResponse(ctx, &gen.SyncSnapshotParams{Scope: []uuid.UUID{projects.JSON200.Projects[0].Id}})
	if err == nil {
		err = meadowboard.CheckResponse(snap.HTTPResponse, snap.Body)
	}
	if err != nil {
		return 0, err
	}
	if snap.JSON200 == nil {
		return 0, fmt.Errorf("sync snapshot: unexpected response %s", snap.Status())
	}
	return snap.JSON200.Seq, nil
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
