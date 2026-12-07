package triage

import (
	"context"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/meadowboard/sdk-go/meadowboard/gen"
)

// countingAPI counts the items triage reads.
type countingAPI struct {
	API
	mu    sync.Mutex
	reads map[uuid.UUID]int
}

func (c *countingAPI) Item(ctx context.Context, id uuid.UUID) (*gen.ItemDetail, error) {
	c.mu.Lock()
	c.reads[id]++
	c.mu.Unlock()
	return c.API.Item(ctx, id)
}

func TestQueue_TriagesEachItemOnce(t *testing.T) {
	it := item(20, "Crash when saving")
	fake := newFake(it)
	api := &countingAPI{API: fake, reads: map[uuid.UUID]int{}}
	clock := now
	q := NewQueue(newTriager(t, api), slog.New(slog.DiscardHandler), 4)
	q.Now = func() time.Time { return clock }

	// A webhook queues the item; its retry and the catch-up feed don't
	// queue it again.
	for range 2 {
		if !q.Enqueue(it.Id) {
			t.Fatal("Enqueue = false, want the item accepted")
		}
	}
	if len(q.ch) != 1 {
		t.Fatalf("queued %d, want 1", len(q.ch))
	}
	ctx := context.Background()
	q.TriageNow(ctx, it.Id)
	if api.reads[it.Id] != 0 {
		t.Fatalf("TriageNow triaged an item that was queued already")
	}
	q.triage(ctx, <-q.ch)
	if api.reads[it.Id] != 1 {
		t.Fatalf("item read %d times, want 1", api.reads[it.Id])
	}

	// An item the feed reports first is triaged at once, and a webhook
	// for it later is acknowledged without queuing.
	other := item(21, "Login is slow")
	fake.Items[other.Id] = gen.ItemDetail{Item: other, Links: []gen.ItemLink{}, Attachments: []gen.Attachment{}}
	q.TriageNow(ctx, other.Id)
	if api.reads[other.Id] != 1 {
		t.Fatalf("TriageNow read the item %d times, want 1", api.reads[other.Id])
	}
	if !q.Enqueue(other.Id) || len(q.ch) != 0 {
		t.Fatalf("a webhook for a triaged item was queued")
	}

	// After two days the queue forgets.
	clock = clock.Add(49 * time.Hour)
	q.TriageNow(ctx, other.Id)
	if api.reads[other.Id] != 2 {
		t.Fatalf("item read %d times after two days, want 2", api.reads[other.Id])
	}
}

func TestQueue_FullQueueForgetsTheItem(t *testing.T) {
	a, b := item(20, "A"), item(21, "B")
	q := NewQueue(newTriager(t, newFake(a)), slog.New(slog.DiscardHandler), 1)
	if !q.Enqueue(a.Id) {
		t.Fatal("first Enqueue = false")
	}
	if q.Enqueue(b.Id) {
		t.Fatal("Enqueue on a full queue = true")
	}
	<-q.ch
	// The redelivery the server makes after the 503 is queued.
	if !q.Enqueue(b.Id) || len(q.ch) != 1 {
		t.Fatal("the redelivered item was not queued")
	}
}
