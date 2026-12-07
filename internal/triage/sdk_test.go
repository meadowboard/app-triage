package triage

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/meadowboard/sdk-go/meadowboard"
)

func sdkFor(t *testing.T, h http.HandlerFunc) *SDK {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	c, err := meadowboard.New(srv.URL+"/v1", meadowboard.WithToken("test"))
	if err != nil {
		t.Fatal(err)
	}
	return NewSDK(c)
}

func TestSDK_SimilarAsksForTheItemsProject(t *testing.T) {
	it := item(20, "Crash")
	api := sdkFor(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/search/similar" {
			http.NotFound(w, r)
			return
		}
		var body map[string]any
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)
		if body["item_id"] != it.Id.String() || body["project"] != project.String() || body["limit"] != float64(10) {
			t.Errorf("request body = %s", raw)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"results":[],"model":"m"}`)
	})
	if _, err := api.Similar(context.Background(), it, 0.8, 10); err != nil {
		t.Fatal(err)
	}
}

func TestSDK_SimilarUnavailable(t *testing.T) {
	api := sdkFor(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusConflict)
		_, _ = io.WriteString(w, `{"title":"Unavailable","status":409,"reason_key":"search.embeddings_unavailable"}`)
	})
	_, err := api.Similar(context.Background(), item(20, "Crash"), 0.8, 10)
	if !IsUnavailable(err) {
		t.Errorf("err = %v, want unavailable", err)
	}
}

func TestSDK_ProposalsListsTheAppsOwnOnEveryPage(t *testing.T) {
	const me = "0193c9e2-0000-7000-8000-0000000000ff"
	it := item(20, "Crash")
	api := sdkFor(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/me":
			_, _ = io.WriteString(w, `{"actor":{"id":"`+me+`","kind":"app","display_name":"Triage"},"scopes":[],"role":"member"}`)
		case "/v1/proposals":
			q := r.URL.Query()
			if q.Get("proposer") != me || q.Get("item") != it.Id.String() {
				t.Errorf("query = %s", r.URL.RawQuery)
			}
			p := `{"id":"0193c9e2-0000-7000-8000-00000000%s","proposer_actor_id":"` + me + `","status":"open","created_at":"2026-12-07T12:00:00Z",` +
				`"mutation":{"name":"addLabel","version":1,"args":{}}}`
			if q.Get("cursor") == "" {
				_, _ = io.WriteString(w, `{"proposals":[`+fmt.Sprintf(p, "0001")+`],"next_cursor":"2"}`)
			} else {
				_, _ = io.WriteString(w, `{"proposals":[`+fmt.Sprintf(p, "0002")+`],"next_cursor":null}`)
			}
		default:
			http.NotFound(w, r)
		}
	})
	ps, err := api.Proposals(context.Background(), it.Id)
	if err != nil {
		t.Fatal(err)
	}
	if len(ps) != 2 {
		t.Errorf("got %d proposals, want both pages", len(ps))
	}
}
