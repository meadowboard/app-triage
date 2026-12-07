package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/meadowboard/app-triage/internal/spectest"
	"github.com/meadowboard/app-triage/internal/triage"
	"github.com/meadowboard/app-triage/internal/triage/triagetest"
	"github.com/meadowboard/sdk-go/meadowboard/gen"
	"github.com/oapi-codegen/nullable"
)

type fakeAccess struct {
	allow  bool
	asked  []uuid.UUID
	scopes []uuid.UUID
}

func (f *fakeAccess) CanSeeProject(_ context.Context, person, projectID uuid.UUID) (bool, error) {
	f.asked = append(f.asked, person)
	f.scopes = append(f.scopes, projectID)
	return f.allow, nil
}

var agent = uuid.MustParse("0193c9e2-0000-7000-8000-0000000000a9")

func toolBody(args string, onBehalfOf string) string {
	b, _ := json.Marshal(map[string]any{
		"call_id":               uuid.NewString(),
		"tool":                  "triage_item",
		"arguments":             json.RawMessage(args),
		"actor_id":              agent,
		"on_behalf_of_actor_id": onBehalfOf,
	})
	return string(b)
}

// callTool posts a signed tool call and returns the result, checked
// against AppToolResult, and its raw body.
func callTool(t *testing.T, s *Server, body string) (toolResult, string) {
	t.Helper()
	rec := serve(s.Handler(), signedRequest(t, "/mcp/triage_item", uuid.NewString(), body))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	var raw map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	spectest.Validate(t, "AppToolResult", raw)
	var res toolResult
	_ = json.Unmarshal(rec.Body.Bytes(), &res)
	return res, rec.Body.String()
}

func toolServer(t *testing.T, self gen.Item, allow bool) (*Server, *fakeAccess) {
	t.Helper()
	s, _, _, _ := uiServer(t, self)
	a := &fakeAccess{allow: allow}
	s.Access = a
	return s, a
}

func TestTriageItemTool_DescribesSuggestions(t *testing.T) {
	self := testItem(20, "Crash when saving")
	s, a := toolServer(t, self, true)
	res, raw := callTool(t, s, toolBody(`{"item_id":"`+self.Id.String()+`"}`, person.String()))
	if res.IsError {
		t.Fatalf("error result: %s", raw)
	}
	var out TriageItemResult
	b, _ := json.Marshal(res.StructuredContent)
	_ = json.Unmarshal(b, &out)
	if out.Item.Number != 20 || len(out.Similar) != 2 || out.Duplicate == nil || out.Duplicate.Number != 12 || out.Proposed != 0 {
		t.Errorf("result = %+v", out)
	}
	if len(res.Content) != 1 || res.Content[0].Type != "text" || !strings.Contains(res.Content[0].Text, `"likely_duplicate"`) {
		t.Errorf("content = %+v", res.Content)
	}
	// Visibility is checked for the person the agent acts for.
	if len(a.asked) != 1 || a.asked[0] != person || a.scopes[0] != project {
		t.Errorf("asked access for %v in %v", a.asked, a.scopes)
	}
}

func TestTriageItemTool_Proposes(t *testing.T) {
	self := testItem(20, "Crash when saving")
	s, _ := toolServer(t, self, true)
	res, raw := callTool(t, s, toolBody(`{"item_id":"`+self.Id.String()+`","propose":true}`, person.String()))
	if res.IsError || !strings.Contains(raw, `"proposed":1`) {
		t.Errorf("result: %s", raw)
	}
}

func TestTriageItemTool_AgentWithoutPrincipal(t *testing.T) {
	self := testItem(20, "Crash when saving")
	s, a := toolServer(t, self, true)
	if res, raw := callTool(t, s, toolBody(`{"item_id":"`+self.Id.String()+`"}`, "")); res.IsError {
		t.Fatalf("error result: %s", raw)
	}
	if len(a.asked) != 1 || a.asked[0] != agent {
		t.Errorf("asked access for %v, want the calling actor", a.asked)
	}
}

// An agent names any item it likes, so the tool must answer for an item
// its person can't see exactly as for one that doesn't exist, and show
// nothing of it (AGENTS.md rule 8).
func TestTriageItemTool_HidesWhatThePersonCannotSee(t *testing.T) {
	visible := testItem(20, "Crash when saving")
	confidential := testItem(21, "Secret crash")
	confidential.Confidential = true
	embargoed := testItem(22, "Embargoed crash")
	embargoed.EmbargoUntil = nullable.NewNullableWithValue(clock.Add(time.Hour))

	for name, tc := range map[string]struct {
		item  gen.Item
		allow bool
		ask   uuid.UUID
	}{
		"project not visible": {visible, false, visible.Id},
		"confidential":        {confidential, true, confidential.Id},
		"embargoed":           {embargoed, true, embargoed.Id},
		"no such item":        {visible, true, uuid.MustParse("0193c9e2-0000-7000-8000-0000000000fe")},
	} {
		t.Run(name, func(t *testing.T) {
			s, _ := toolServer(t, tc.item, tc.allow)
			res, raw := callTool(t, s, toolBody(`{"item_id":"`+tc.ask.String()+`","propose":true}`, person.String()))
			if !res.IsError || res.StructuredContent != nil || !strings.HasSuffix(res.Content[0].Text, "(item.not_found)") {
				t.Errorf("result: %s", raw)
			}
			for _, leak := range []string{"Crash", "Secret", "Embargoed", "App crashes", "#12"} {
				if strings.Contains(raw, leak) {
					t.Errorf("result leaks %q: %s", leak, raw)
				}
			}
		})
	}
}

func TestTriageItemTool_BadArguments(t *testing.T) {
	self := testItem(20, "Crash when saving")
	s, _ := toolServer(t, self, true)
	for _, args := range []string{`{}`, `{"item_id":"nope"}`, `{"item_id":"` + self.Id.String() + `","extra":1}`, `[]`} {
		res, raw := callTool(t, s, toolBody(args, person.String()))
		if !res.IsError || !strings.HasSuffix(res.Content[0].Text, "(triage.args_invalid)") {
			t.Errorf("%s: %s", args, raw)
		}
	}
}

func TestTriageItemTool_Unavailable(t *testing.T) {
	self := testItem(20, "Crash when saving")
	s, _ := toolServer(t, self, true)
	s.Triager.API.(*triagetest.Fake).SimilarErr = triage.ErrSimilarityUnavailable
	res, raw := callTool(t, s, toolBody(`{"item_id":"`+self.Id.String()+`"}`, person.String()))
	if !res.IsError || !strings.HasSuffix(res.Content[0].Text, "(search.embeddings_unavailable)") {
		t.Errorf("result: %s", raw)
	}
}

func TestTriageItemTool_RejectsUnsignedCalls(t *testing.T) {
	self := testItem(20, "Crash when saving")
	s, _ := toolServer(t, self, true)
	rec := serve(s.Handler(), unsignedPost("/mcp/triage_item", toolBody(`{"item_id":"`+self.Id.String()+`"}`, person.String())))
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("status %d", rec.Code)
	}
}
