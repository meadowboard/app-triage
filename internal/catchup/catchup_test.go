package catchup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/meadowboard/sdk-go/meadowboard"
)

const projectID = "0193c9e2-0000-7000-8000-000000000001"

func itemCreated(seq int64, item string) string {
	return fmt.Sprintf(`{"seq":%d,"id":"0193c9e2-0000-7000-8000-%012d","type":"item.created","schema_version":1,`+
		`"workspace_id":"0193c9e2-0000-7000-8000-0000000000aa","occurred_at":"2026-12-07T12:00:00Z",`+
		`"actor":{"id":"0193c9e2-0000-7000-8000-0000000000ab","kind":"human"},`+
		`"subject":{"kind":"item","id":"%[3]s"},`+
		`"payload":{"item":{"id":"%[3]s","project_id":"`+projectID+`","number":20,`+
		`"title":"Crash","body_md":"","status_id":"0193c9e2-0000-7000-8000-0000000000ac","priority":0,`+
		`"assignee_actor_id":null,"cycle_id":null,"release_id":null,"parent_item_id":null,"start_on":null,"due_on":null,`+
		`"estimate":null,"label_ids":[],"custom_fields":{},"rank":"a0","confidential":false,"embargo_until":null,"version":1,`+
		`"created_by_actor_id":"0193c9e2-0000-7000-8000-0000000000ab","created_at":"2026-12-07T12:00:00Z","updated_at":"2026-12-07T12:00:00Z"}}}`,
		seq, seq, item)
}

func otherEvent(seq int64) string {
	return fmt.Sprintf(`{"seq":%d,"id":"0193c9e2-0000-7000-8000-%012d","type":"project.updated","schema_version":1,`+
		`"workspace_id":"0193c9e2-0000-7000-8000-0000000000aa","occurred_at":"2026-12-07T12:00:00Z",`+
		`"actor":{"id":"0193c9e2-0000-7000-8000-0000000000ab","kind":"human"},`+
		`"subject":{"kind":"project","id":"`+projectID+`"},"payload":{}}`, seq, seq)
}

// fakeServer serves the pull feed from a fixed log, and a snapshot whose
// seq is head.
type fakeServer struct {
	mu       sync.Mutex
	log      map[int64]string // seq -> event JSON
	head     int64
	oldest   int64 // cursors below this get 410
	afters   []int64
	projects int
}

func (f *fakeServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	switch r.URL.Path {
	case "/v1/projects":
		if f.projects == 0 {
			_, _ = io.WriteString(w, `{"projects":[],"next_cursor":null}`)
			return
		}
		_, _ = io.WriteString(w, `{"projects":[{"id":"`+projectID+`","key":"WEB","name":"Web","description_md":"","visibility":"workspace",`+
			`"archived":false,"created_at":"2026-12-07T12:00:00Z","updated_at":"2026-12-07T12:00:00Z"}],"next_cursor":null}`)
	case "/v1/sync/snapshot":
		if r.URL.Query().Get("scope") != projectID {
			http.Error(w, "", http.StatusBadRequest)
			return
		}
		_, _ = fmt.Fprintf(w, `{"seq":%d,"projects":[],"statuses":[],"labels":[],"cycles":[],"releases":[],"teams":[],"views":[],`+
			`"favorites":[],"preferences":{},"items":[],"item_links":[],"comments":[],"attachments":[],"actors":[]}`, f.head)
	case "/v1/sync/events":
		after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
		f.afters = append(f.afters, after)
		if after < f.oldest {
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusGone)
			_, _ = io.WriteString(w, `{"type":"about:blank","title":"Gone","status":410,"reason_key":"problem.cursor_too_old"}`)
			return
		}
		var seqs []int64
		for s := range f.log {
			if s > after {
				seqs = append(seqs, s)
			}
		}
		slices.Sort(seqs)
		_, _ = io.WriteString(w, `{"events":[`)
		for i, s := range seqs {
			if i > 0 {
				_, _ = io.WriteString(w, ",")
			}
			_, _ = io.WriteString(w, f.log[s])
		}
		_, _ = fmt.Fprintf(w, `],"next_after":%d}`, max(f.head, after))
	default:
		http.NotFound(w, r)
	}
}

type memCursor struct {
	mu    sync.Mutex
	seq   int64
	ok    bool
	saves int
}

func (c *memCursor) Load() (int64, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.seq, c.ok, nil
}

func (c *memCursor) Save(seq int64) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.seq, c.ok = seq, true
	c.saves++
	return nil
}

type triaged struct {
	mu  sync.Mutex
	ids []string
}

func (t *triaged) triage(_ context.Context, id uuid.UUID) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.ids = append(t.ids, id.String())
}

func (t *triaged) list() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return slices.Clone(t.ids)
}

// run runs a Runner against srv until cond holds, then stops it.
func run(t *testing.T, srv *fakeServer, cur Cursor, cond func() bool) *triaged {
	t.Helper()
	hs := httptest.NewServer(srv)
	t.Cleanup(hs.Close)
	client, err := meadowboard.New(hs.URL + "/v1")
	if err != nil {
		t.Fatal(err)
	}
	got := &triaged{}
	r := &Runner{Client: client, Triage: got.triage, Interval: 10 * time.Millisecond,
		Log: slog.New(slog.DiscardHandler), saveEvery: -1}
	if cur != nil {
		r.Cursor = cur
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- r.Run(ctx) }()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			cancel()
			t.Fatalf("condition not met; triaged %v, Run = %v", got.list(), <-done)
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("Run = %v, want context.Canceled", err)
	}
	return got
}

const (
	item1 = "0193c9e2-0000-7000-8000-000000000021"
	item2 = "0193c9e2-0000-7000-8000-000000000022"
	item3 = "0193c9e2-0000-7000-8000-000000000023"
)

func TestRunner_ResumesFromTheStoredCursor(t *testing.T) {
	srv := &fakeServer{projects: 1, head: 13, log: map[int64]string{
		10: itemCreated(10, item1), // before the cursor: triaged already
		11: itemCreated(11, item2),
		12: otherEvent(12),
		13: itemCreated(13, item3),
	}}
	cur := &memCursor{seq: 10, ok: true}
	got := run(t, srv, cur, func() bool {
		seq, _, _ := cur.Load()
		return seq == 13
	})
	if want := []string{item2, item3}; !slices.Equal(got.list(), want) {
		t.Errorf("triaged %v, want %v", got.list(), want)
	}
	if srv.afters[0] != 10 {
		t.Errorf("first request after=%d, want the stored 10", srv.afters[0])
	}
}

func TestRunner_StartsAtTheNewestEventWithoutACursor(t *testing.T) {
	srv := &fakeServer{projects: 1, head: 11, log: map[int64]string{
		10: itemCreated(10, item1),
		11: itemCreated(11, item2),
	}}
	cur := &memCursor{}
	got := run(t, srv, cur, func() bool {
		srv.mu.Lock()
		defer srv.mu.Unlock()
		if len(srv.afters) < 2 {
			return false
		}
		// A new event arrives once the feed has caught up.
		if _, ok := srv.log[12]; !ok {
			srv.log[12], srv.head = itemCreated(12, item3), 12
		}
		seq, _, _ := cur.Load()
		return seq == 12
	})
	if want := []string{item3}; !slices.Equal(got.list(), want) {
		t.Errorf("triaged %v, want only the item created after the start, %v", got.list(), want)
	}
}

func TestRunner_RestartsAtTheNewestEventWhenTheCursorIsTooOld(t *testing.T) {
	srv := &fakeServer{projects: 1, head: 21, oldest: 15, log: map[int64]string{
		20: itemCreated(20, item1),
		21: itemCreated(21, item2),
	}}
	cur := &memCursor{seq: 3, ok: true}
	got := run(t, srv, cur, func() bool {
		seq, _, _ := cur.Load()
		return seq == 21
	})
	if len(got.list()) != 0 {
		t.Errorf("triaged %v, want nothing: the log after the old cursor is gone", got.list())
	}
}

func TestRunner_WaitsForAProject(t *testing.T) {
	srv := &fakeServer{head: 5, log: map[int64]string{}}
	cur := &memCursor{}
	run(t, srv, cur, func() bool {
		srv.mu.Lock()
		defer srv.mu.Unlock()
		srv.projects = 1 // the first project appears later
		seq, ok, _ := cur.Load()
		return ok && seq == 5
	})
}

func TestFileCursor(t *testing.T) {
	dir := t.TempDir()
	c := &FileCursor{Path: filepath.Join(dir, "cursor.json"), APIURL: "https://a.example/v1", ClientID: "app_1"}
	if _, ok, err := c.Load(); ok || err != nil {
		t.Fatalf("Load of a missing file = %v, %v; want none", ok, err)
	}
	if err := c.Save(42); err != nil {
		t.Fatal(err)
	}
	if seq, ok, err := c.Load(); seq != 42 || !ok || err != nil {
		t.Fatalf("Load = %d, %v, %v; want 42", seq, ok, err)
	}
	for _, other := range []*FileCursor{
		{Path: c.Path, APIURL: "https://b.example/v1", ClientID: "app_1"},
		{Path: c.Path, APIURL: c.APIURL, ClientID: "app_2"},
	} {
		if _, ok, err := other.Load(); ok || err != nil {
			t.Errorf("Load for another installation = %v, %v; want none", ok, err)
		}
	}
	matches, _ := filepath.Glob(filepath.Join(dir, ".cursor-*"))
	if len(matches) != 0 {
		t.Errorf("temporary files left: %v", matches)
	}
}
