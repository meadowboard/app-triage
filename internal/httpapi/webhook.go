package httpapi

import (
	"encoding/json"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/meadowboard/sdk-go/events"
	"github.com/meadowboard/sdk-go/meadowboard/gen"
)

// maxBody bounds what the app reads of a request from the server.
const maxBody = 1 << 20

// Enqueuer accepts items to triage in the background.
type Enqueuer interface {
	Enqueue(itemID uuid.UUID) bool
}

// readSigned reads a request body and verifies its signature with the
// app's signing secret (specs/webhooks.md). It writes the error response
// and returns ok false when the request must not be processed.
func (s *Server) readSigned(w http.ResponseWriter, r *http.Request) (id string, body []byte, ok bool) {
	if s.Verifier == nil {
		// Not installed yet: the signing secret comes from the installation.
		http.Error(w, "", http.StatusServiceUnavailable)
		return "", nil, false
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil {
		http.Error(w, "", http.StatusRequestEntityTooLarge)
		return "", nil, false
	}
	id, err = s.Verifier.Verify(r.Header, body)
	if err != nil {
		http.Error(w, "", http.StatusUnauthorized)
		return "", nil, false
	}
	return id, body, true
}

// handleWebhook receives event deliveries. It triages new items in the
// background and answers at once.
func (s *Server) handleWebhook(w http.ResponseWriter, r *http.Request) {
	id, body, ok := s.readSigned(w, r)
	if !ok {
		return
	}
	if s.seen.has(id) {
		w.WriteHeader(http.StatusNoContent) // a retry of a delivery already handled
		return
	}
	var ev events.Event
	if err := json.Unmarshal(body, &ev); err != nil {
		http.Error(w, "", http.StatusBadRequest)
		return
	}
	if ev.Type == "item.created" {
		p, err := events.DecodePayload(ev)
		created, isCreated := p.(*gen.ItemCreatedPayload)
		if err != nil || !isCreated {
			http.Error(w, "", http.StatusBadRequest)
			return
		}
		if !s.Queue.Enqueue(created.Item.Id) {
			s.Log.Warn("triage queue full, asking for redelivery", "item_id", created.Item.Id)
			w.Header().Set("Retry-After", "60")
			http.Error(w, "", http.StatusServiceUnavailable)
			return
		}
	}
	// Other events (access.revoked, types added later) need nothing: the
	// app keeps no copy of items.
	s.seen.add(id)
	w.WriteHeader(http.StatusNoContent)
}

// seenIDs remembers delivery ids for 48 hours, as specs/webhooks.md asks,
// so retries of a handled delivery are dropped. It lives in memory: after
// a restart, a retry is triaged again, which proposes nothing new.
type seenIDs struct {
	mu  sync.Mutex
	ids map[string]time.Time
	now func() time.Time
}

const seenFor = 48 * time.Hour

func (s *seenIDs) has(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	at, ok := s.ids[id]
	return ok && s.now().Sub(at) < seenFor
}

func (s *seenIDs) add(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	if s.ids == nil {
		s.ids = map[string]time.Time{}
	}
	if len(s.ids) >= 1024 && len(s.ids)%1024 == 0 {
		for k, at := range s.ids {
			if now.Sub(at) >= seenFor {
				delete(s.ids, k)
			}
		}
	}
	s.ids[id] = now
}
