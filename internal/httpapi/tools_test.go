package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/meadowboard/app-triage/internal/spectest"
	"github.com/meadowboard/app-triage/internal/triage"
	"github.com/meadowboard/app-triage/internal/triage/triagetest"
	"github.com/meadowboard/sdk-go/meadowboard"
	"github.com/meadowboard/sdk-go/meadowboard/gen"
	"github.com/oapi-codegen/nullable"
)

var agent = uuid.MustParse("0193c9e2-0000-7000-8000-0000000000a9")

func toolBody(callID, args string) string {
	b, _ := json.Marshal(map[string]any{
		"call_id":               callID,
		"tool":                  "triage_item",
		"arguments":             json.RawMessage(args),
		"actor_id":              agent,
		"on_behalf_of_actor_id": person,
		"access_token":          "mbc_test",
	})
	return string(b)
}

type toolResult struct {
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	StructuredContent any  `json:"structuredContent"`
	IsError           bool `json:"isError"`
}

// callTool posts a signed tool call and returns the result, checked
// against AppToolResult, and its raw body.
func callTool(t *testing.T, s *Server, args string) (toolResult, string) {
	t.Helper()
	id := uuid.NewString()
	rec := serve(s.Handler(), signedRequest(t, "/mcp/triage_item", id, toolBody(id, args)))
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

// toolServer returns a server and the API as its callers see it. The app's
// own API holds the same items, so a test can tell which one was used.
func toolServer(t *testing.T, self gen.Item) (s *Server, app, caller *triagetest.Fake) {
	t.Helper()
	s, app, dup, near := uiServer(t, self)
	caller = triagetest.New(self, gen.SimilarItem{Item: dup, Score: 0.95}, gen.SimilarItem{Item: near, Score: 0.84})
	s.APIURL = "https://meadowboard.example.com/v1"
	s.CallerAPI = func(*meadowboard.Client) triage.API { return caller }
	return s, app, caller
}

func TestTriageItemTool_DescribesSuggestions(t *testing.T) {
	self := testItem(20, "Crash when saving")
	s, _, _ := toolServer(t, self)
	res, raw := callTool(t, s, `{"item_id":"`+self.Id.String()+`"}`)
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
}

// What the caller asks for is the caller's change, not the app's own.
func TestTriageItemTool_ProposesAsTheCaller(t *testing.T) {
	self := testItem(20, "Crash when saving")
	s, app, caller := toolServer(t, self)
	res, raw := callTool(t, s, `{"item_id":"`+self.Id.String()+`","propose":true}`)
	if res.IsError || !strings.Contains(raw, `"proposed":1`) {
		t.Errorf("result: %s", raw)
	}
	if len(caller.Proposed) != 1 || len(app.Proposed) != 0 {
		t.Errorf("proposed %d as the caller and %d as the app", len(caller.Proposed), len(app.Proposed))
	}
}

// An agent names any item it likes, so the tool must answer for an item
// its person can't see exactly as for one that doesn't exist, and show
// nothing of it (AGENTS.md rule 8). The app itself sees every item here.
func TestTriageItemTool_HidesWhatTheCallerCannotSee(t *testing.T) {
	hidden := testItem(20, "Crash when saving")
	confidential := testItem(21, "Secret crash")
	confidential.Confidential = true
	embargoed := testItem(22, "Embargoed crash")
	embargoed.EmbargoUntil = nullable.NewNullableWithValue(clock.Add(time.Hour))

	for name, tc := range map[string]struct {
		item    gen.Item
		visible bool
	}{
		"not visible to the caller": {hidden, false},
		"confidential":              {confidential, true},
		"embargoed":                 {embargoed, true},
	} {
		t.Run(name, func(t *testing.T) {
			s, app, caller := toolServer(t, tc.item)
			if !tc.visible {
				delete(caller.Items, tc.item.Id)
			}
			res, raw := callTool(t, s, `{"item_id":"`+tc.item.Id.String()+`","propose":true}`)
			if !res.IsError || res.StructuredContent != nil || !strings.HasSuffix(res.Content[0].Text, "(item.not_found)") {
				t.Errorf("result: %s", raw)
			}
			for _, leak := range []string{"Crash", "Secret", "Embargoed", "App crashes", "#12"} {
				if strings.Contains(raw, leak) {
					t.Errorf("result leaks %q: %s", leak, raw)
				}
			}
			if len(app.Proposed)+len(caller.Proposed) != 0 {
				t.Error("proposed a change")
			}
		})
	}
}

// Without the caller's token the app must not fall back to its own access.
func TestTriageItemTool_NeedsTheCallersAccess(t *testing.T) {
	self := testItem(20, "Crash when saving")
	s, _, _ := toolServer(t, self)
	id := uuid.NewString()
	body := strings.Replace(toolBody(id, `{"item_id":"`+self.Id.String()+`"}`), "mbc_test", "", 1)
	rec := serve(s.Handler(), signedRequest(t, "/mcp/triage_item", id, body))
	if raw := rec.Body.String(); !strings.Contains(raw, "(triage.failed)") || strings.Contains(raw, "Crash") {
		t.Errorf("result: %s", raw)
	}
}

func TestTriageItemTool_BadArguments(t *testing.T) {
	self := testItem(20, "Crash when saving")
	s, _, _ := toolServer(t, self)
	for _, args := range []string{`{}`, `{"item_id":"nope"}`, `{"item_id":"` + self.Id.String() + `","extra":1}`, `[]`} {
		res, raw := callTool(t, s, args)
		if !res.IsError || !strings.HasSuffix(res.Content[0].Text, "(triage.args_invalid)") {
			t.Errorf("%s: %s", args, raw)
		}
	}
}

func TestTriageItemTool_Unavailable(t *testing.T) {
	self := testItem(20, "Crash when saving")
	s, _, caller := toolServer(t, self)
	caller.SimilarErr = triage.ErrSimilarityUnavailable
	res, raw := callTool(t, s, `{"item_id":"`+self.Id.String()+`"}`)
	if !res.IsError || !strings.HasSuffix(res.Content[0].Text, "(search.embeddings_unavailable)") {
		t.Errorf("result: %s", raw)
	}
}

func TestTriageItemTool_RejectsUnsignedCalls(t *testing.T) {
	self := testItem(20, "Crash when saving")
	s, _, _ := toolServer(t, self)
	rec := serve(s.Handler(), unsignedPost("/mcp/triage_item", toolBody(uuid.NewString(), `{"item_id":"`+self.Id.String()+`"}`)))
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("status %d", rec.Code)
	}
}
