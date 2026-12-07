package triage

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"
)

// Queue triages items in the background, so webhook deliveries are
// acknowledged within the server's 10-second limit.
type Queue struct {
	Triager *Triager
	Log     *slog.Logger
	// Timeout bounds the triage of one item. Defaults to 2 minutes.
	Timeout time.Duration

	ch chan uuid.UUID
}

// NewQueue returns a queue that holds at most size waiting items.
func NewQueue(t *Triager, log *slog.Logger, size int) *Queue {
	return &Queue{Triager: t, Log: log, ch: make(chan uuid.UUID, size)}
}

// Enqueue adds an item without blocking. It reports false when the queue
// is full; the caller should ask the server to deliver the event again.
func (q *Queue) Enqueue(itemID uuid.UUID) bool {
	select {
	case q.ch <- itemID:
		return true
	default:
		return false
	}
}

// Run triages queued items with the given number of workers until ctx
// ends.
func (q *Queue) Run(ctx context.Context, workers int) {
	var wg sync.WaitGroup
	for range max(workers, 1) {
		wg.Go(func() {
			for {
				select {
				case <-ctx.Done():
					return
				case id := <-q.ch:
					q.triage(ctx, id)
				}
			}
		})
	}
	wg.Wait()
}

func (q *Queue) triage(ctx context.Context, id uuid.UUID) {
	timeout := q.Timeout
	if timeout == 0 {
		timeout = 2 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	out, err := q.Triager.Triage(ctx, id)
	switch {
	case IsUnavailable(err):
		q.Log.Info("similarity search unavailable, item skipped", "item_id", id)
	case err != nil:
		q.Log.Error("triage failed", "item_id", id, "error", err)
	default:
		q.Log.Info("triaged", "item_id", id, "proposed", out.Proposed,
			"duplicate", out.Suggestions.Duplicate != nil, "labels", len(out.Suggestions.Labels))
	}
}
