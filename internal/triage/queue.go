package triage

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"
)

// Queue triages items in the background, so webhook deliveries are
// acknowledged within the server's 10-second limit. It triages each item
// once: a webhook delivery and the catch-up feed (package catchup) both
// report a new item, and the second report is ignored.
type Queue struct {
	Triager *Triager
	Log     *slog.Logger
	// Timeout bounds the triage of one item. Defaults to 2 minutes.
	Timeout time.Duration
	// Now returns the current time. Defaults to time.Now.
	Now func() time.Time

	ch chan uuid.UUID

	mu   sync.Mutex
	seen map[uuid.UUID]time.Time
}

// seenItemsFor is how long the queue remembers an item it triaged. The
// server retries a webhook delivery for less than that.
const seenItemsFor = 48 * time.Hour

// NewQueue returns a queue that holds at most size waiting items.
func NewQueue(t *Triager, log *slog.Logger, size int) *Queue {
	return &Queue{Triager: t, Log: log, ch: make(chan uuid.UUID, size)}
}

// Enqueue adds an item without blocking. It reports false when the queue
// is full; the caller should ask the server to deliver the event again.
// An item queued or triaged already is accepted and not queued again.
func (q *Queue) Enqueue(itemID uuid.UUID) bool {
	if !q.claim(itemID) {
		return true
	}
	select {
	case q.ch <- itemID:
		return true
	default:
		q.release(itemID)
		return false
	}
}

// TriageNow triages an item before it returns, unless it was queued or
// triaged already. The catch-up feed uses it, so it moves its cursor past
// an item only once the item is triaged.
func (q *Queue) TriageNow(ctx context.Context, itemID uuid.UUID) {
	if q.claim(itemID) {
		q.triage(ctx, itemID)
	}
}

// claim marks an item as handled. It reports false when it was already.
func (q *Queue) claim(id uuid.UUID) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	now := time.Now()
	if q.Now != nil {
		now = q.Now()
	}
	if at, ok := q.seen[id]; ok && now.Sub(at) < seenItemsFor {
		return false
	}
	if q.seen == nil {
		q.seen = map[uuid.UUID]time.Time{}
	}
	if len(q.seen) >= 1024 && len(q.seen)%1024 == 0 {
		for k, at := range q.seen {
			if now.Sub(at) >= seenItemsFor {
				delete(q.seen, k)
			}
		}
	}
	q.seen[id] = now
	return true
}

func (q *Queue) release(id uuid.UUID) {
	q.mu.Lock()
	defer q.mu.Unlock()
	delete(q.seen, id)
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
