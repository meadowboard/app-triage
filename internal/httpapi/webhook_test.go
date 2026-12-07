package httpapi

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/meadowboard/sdk-go/webhooks"
)

// testSecret is a made-up signing secret for tests only.
var testSecret = "whsec_" + base64.StdEncoding.EncodeToString([]byte("test-signing-secret-32-bytes-long"))

type fakeQueue struct {
	mu    sync.Mutex
	items []uuid.UUID
	full  bool
}

func (q *fakeQueue) Enqueue(id uuid.UUID) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.full {
		return false
	}
	q.items = append(q.items, id)
	return true
}

func signedServer(t *testing.T) (*Server, *fakeQueue) {
	t.Helper()
	s := newTestServer(t)
	v, err := webhooks.NewVerifier(testSecret)
	if err != nil {
		t.Fatal(err)
	}
	q := &fakeQueue{}
	s.Verifier, s.Queue = v, q
	return s, q
}

// signedRequest builds a request signed as specs/webhooks.md describes.
func signedRequest(t *testing.T, path, id, body string) *http.Request {
	t.Helper()
	key, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(testSecret, "whsec_"))
	if err != nil {
		t.Fatal(err)
	}
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(id + "." + ts + "." + body))
	r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("webhook-id", id)
	r.Header.Set("webhook-timestamp", ts)
	r.Header.Set("webhook-signature", "v1,"+base64.StdEncoding.EncodeToString(mac.Sum(nil)))
	return r
}

func serve(h http.Handler, r *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	return rec
}

const itemID = "0193c9e2-0000-7000-8000-000000000020"

func createdEvent(id string) string {
	return `{"seq":7,"id":"` + id + `","type":"item.created","schema_version":1,` +
		`"workspace_id":"0193c9e2-0000-7000-8000-0000000000aa","occurred_at":"2026-12-07T12:00:00Z",` +
		`"actor":{"id":"0193c9e2-0000-7000-8000-0000000000ab","kind":"human"},` +
		`"subject":{"kind":"item","id":"` + itemID + `"},` +
		`"payload":{"item":{"id":"` + itemID + `","project_id":"0193c9e2-0000-7000-8000-000000000001","number":20,` +
		`"title":"Crash","body_md":"","status_id":"0193c9e2-0000-7000-8000-0000000000ac","priority":0,` +
		`"assignee_actor_id":null,"cycle_id":null,"release_id":null,"parent_item_id":null,"start_on":null,"due_on":null,` +
		`"estimate":null,"label_ids":[],"custom_fields":{},"rank":"a0","confidential":false,"embargo_until":null,"version":1,` +
		`"created_by_actor_id":"0193c9e2-0000-7000-8000-0000000000ab","created_at":"2026-12-07T12:00:00Z","updated_at":"2026-12-07T12:00:00Z"}}}`
}

func TestWebhook_QueuesNewItems(t *testing.T) {
	s, q := signedServer(t)
	h := s.Handler()
	id := "0193c9e2-0000-7000-8000-0000000000e1"
	rec := serve(h, signedRequest(t, "/hooks/meadowboard", id, createdEvent(id)))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status %d", rec.Code)
	}
	if len(q.items) != 1 || q.items[0].String() != itemID {
		t.Fatalf("queued %v", q.items)
	}

	// A retry of the same delivery is acknowledged and not queued again.
	if rec := serve(h, signedRequest(t, "/hooks/meadowboard", id, createdEvent(id))); rec.Code != http.StatusNoContent {
		t.Errorf("retry: status %d", rec.Code)
	}
	if len(q.items) != 1 {
		t.Errorf("retry queued the item again: %v", q.items)
	}
}

func TestWebhook_RejectsUnsignedAndTampered(t *testing.T) {
	s, q := signedServer(t)
	h := s.Handler()
	id := "0193c9e2-0000-7000-8000-0000000000e2"

	unsigned := httptest.NewRequest(http.MethodPost, "/hooks/meadowboard", strings.NewReader(createdEvent(id)))
	if rec := serve(h, unsigned); rec.Code != http.StatusUnauthorized {
		t.Errorf("unsigned: status %d", rec.Code)
	}

	tampered := signedRequest(t, "/hooks/meadowboard", id, createdEvent(id))
	tampered.Body = httptestBody(strings.Replace(createdEvent(id), `"number":20`, `"number":21`, 1))
	if rec := serve(h, tampered); rec.Code != http.StatusUnauthorized {
		t.Errorf("tampered: status %d", rec.Code)
	}
	if len(q.items) != 0 {
		t.Errorf("queued %v", q.items)
	}
}

func httptestBody(s string) *readCloser { return &readCloser{strings.NewReader(s)} }

type readCloser struct{ *strings.Reader }

func (readCloser) Close() error { return nil }

func TestWebhook_FullQueueAsksForRedelivery(t *testing.T) {
	s, q := signedServer(t)
	q.full = true
	h := s.Handler()
	id := "0193c9e2-0000-7000-8000-0000000000e3"
	rec := serve(h, signedRequest(t, "/hooks/meadowboard", id, createdEvent(id)))
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("status %d, Retry-After %q", rec.Code, rec.Header().Get("Retry-After"))
	}
	// The redelivery is processed once there is room.
	q.full = false
	if rec := serve(h, signedRequest(t, "/hooks/meadowboard", id, createdEvent(id))); rec.Code != http.StatusNoContent || len(q.items) != 1 {
		t.Errorf("redelivery: status %d, queued %v", rec.Code, q.items)
	}
}

func TestWebhook_OtherEventsAreAcknowledged(t *testing.T) {
	s, q := signedServer(t)
	id := "0193c9e2-0000-7000-8000-0000000000e4"
	body := strings.Replace(createdEvent(id), `"type":"item.created"`, `"type":"something.new"`, 1)
	if rec := serve(s.Handler(), signedRequest(t, "/hooks/meadowboard", id, body)); rec.Code != http.StatusNoContent {
		t.Errorf("status %d", rec.Code)
	}
	if len(q.items) != 0 {
		t.Errorf("queued %v", q.items)
	}
}

func TestWebhook_NotInstalledYet(t *testing.T) {
	s := newTestServer(t)
	id := "0193c9e2-0000-7000-8000-0000000000e5"
	if rec := serve(s.Handler(), signedRequest(t, "/hooks/meadowboard", id, createdEvent(id))); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("status %d", rec.Code)
	}
}

func TestSeenIDs_Expire(t *testing.T) {
	now := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	s := seenIDs{now: func() time.Time { return now }}
	s.add("a")
	if !s.has("a") {
		t.Fatal("not remembered")
	}
	now = now.Add(48 * time.Hour)
	if s.has("a") {
		t.Error("remembered after 48 hours")
	}
}

func unsignedPost(path, body string) *http.Request {
	return httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
}
