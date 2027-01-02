package httpapi

import (
	"encoding/json"
	"net/http"
	"strconv"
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

var (
	project = uuid.MustParse("0193c9e2-0000-7000-8000-000000000001")
	person  = uuid.MustParse("0193c9e2-0000-7000-8000-0000000000ab")
	clock   = time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
)

func testItem(n int, title string) gen.Item {
	return gen.Item{
		Id:           uuid.NewSHA1(uuid.NameSpaceOID, []byte(strconv.Itoa(n))),
		ProjectId:    project,
		Number:       n,
		Title:        title,
		LabelIds:     []uuid.UUID{},
		EmbargoUntil: nullable.NewNullNullable[time.Time](),
	}
}

// uiServer is a configured app whose API holds newItem, with dup (0.95)
// and near (0.84) as its similar items.
func uiServer(t *testing.T, newItem gen.Item) (*Server, *triagetest.Fake, gen.Item, gen.Item) {
	t.Helper()
	s, _ := signedServer(t)
	dup, near := testItem(12, "App crashes on save"), testItem(13, "Saving is slow")
	api := triagetest.New(newItem, gen.SimilarItem{Item: dup, Score: 0.95}, gen.SimilarItem{Item: near, Score: 0.84})
	s.Triager = &triage.Triager{API: api, Settings: triage.DefaultSettings, Messages: s.Catalog, Locale: "en", Now: func() time.Time { return clock }}
	return s, api, dup, near
}

func uiBody(slot string, itemID *uuid.UUID, action string) string {
	call := map[string]any{
		"action": nil,
		"context": map[string]any{
			"slot": slot, "action_id": nil, "item_id": itemID, "project_id": project,
			"actor_id": person, "locale": "en",
		},
	}
	if action != "" {
		call["action"] = action
	}
	b, _ := json.Marshal(call)
	return string(b)
}

// render posts a signed UI call and returns the tree, checked against the
// specs, and all of its text.
func render(t *testing.T, s *Server, path, body string) (map[string]any, string) {
	t.Helper()
	rec := serve(s.Handler(), signedRequest(t, path, uuid.NewString(), body))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	var tree map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &tree); err != nil {
		t.Fatal(err)
	}
	spectest.Validate(t, "AppUiNode", tree)
	return tree, rec.Body.String()
}

func TestPanel_ListsSimilarItems(t *testing.T) {
	self := testItem(20, "Crash when saving")
	s, api, dup, _ := uiServer(t, self)
	_, text := render(t, s, "/ui/panel", uiBody("item_side_panel", &self.Id, ""))
	for _, want := range []string{"#12 App crashes on save", "95% similar", "#13 Saving is slow", "dup-" + dup.Id.String()} {
		if !strings.Contains(text, want) {
			t.Errorf("panel lacks %q: %s", want, text)
		}
	}
	if len(api.Proposed) != 0 || len(api.Linked) != 0 {
		t.Error("rendering changed something")
	}
}

func TestPanel_MarksADuplicateWhenAsked(t *testing.T) {
	self := testItem(20, "Crash when saving")
	s, api, dup, _ := uiServer(t, self)
	_, text := render(t, s, "/ui/panel", uiBody("item_side_panel", &self.Id, "dup-"+dup.Id.String()))
	if len(api.Linked) != 1 || api.Linked[0].FromItemId != self.Id || api.Linked[0].ToItemId != dup.Id {
		t.Fatalf("linked %+v", api.Linked)
	}
	for _, want := range []string{"Marked as a duplicate of #12.", "Marked as duplicate"} {
		if !strings.Contains(text, want) {
			t.Errorf("panel lacks %q: %s", want, text)
		}
	}
	if strings.Contains(text, "dup-"+dup.Id.String()) {
		t.Error("the panel still offers to mark the linked item")
	}
}

func TestPanel_LinkTurnedIntoProposal(t *testing.T) {
	self := testItem(20, "Crash when saving")
	s, api, dup, _ := uiServer(t, self)
	api.LinkStatus = gen.MutationResultStatusProposed
	_, text := render(t, s, "/ui/panel", uiBody("item_side_panel", &self.Id, "dup-"+dup.Id.String()))
	if !strings.Contains(text, "Sent for review: duplicate of #12.") {
		t.Errorf("panel: %s", text)
	}
}

// The action comes from the person's client, so it may name any item.
// Only an item the panel offers may be linked.
func TestPanel_RefusesToLinkItemsItDoesNotOffer(t *testing.T) {
	self := testItem(20, "Crash when saving")
	s, api, _, near := uiServer(t, self)
	for _, other := range []uuid.UUID{
		uuid.MustParse("0193c9e2-0000-7000-8000-0000000000ff"), // not similar at all, maybe not visible to the person
		near.Id, // similar, but below the duplicate threshold
	} {
		_, text := render(t, s, "/ui/panel", uiBody("item_side_panel", &self.Id, "dup-"+other.String()))
		if !strings.Contains(text, "isn’t among the similar items") {
			t.Errorf("panel: %s", text)
		}
	}
	if len(api.Linked) != 0 {
		t.Errorf("linked %+v", api.Linked)
	}
}

func TestPanel_CheckAgainProposes(t *testing.T) {
	self := testItem(20, "Crash when saving")
	s, api, _, _ := uiServer(t, self)
	_, text := render(t, s, "/ui/panel", uiBody("item_side_panel", &self.Id, "retriage"))
	if len(api.Proposed) != 1 || !strings.Contains(text, "Suggested 1 change for review.") {
		t.Errorf("proposed %d, panel: %s", len(api.Proposed), text)
	}
}

func TestPanel_RestrictedItemShowsNoOtherItems(t *testing.T) {
	for name, edit := range map[string]func(*gen.Item){
		"confidential": func(it *gen.Item) { it.Confidential = true },
		"embargoed":    func(it *gen.Item) { it.EmbargoUntil = nullable.NewNullableWithValue(clock.Add(time.Hour)) },
	} {
		t.Run(name, func(t *testing.T) {
			self := testItem(20, "Crash when saving")
			edit(&self)
			s, api, dup, _ := uiServer(t, self)
			for _, action := range []string{"", "retriage", "dup-" + dup.Id.String()} {
				_, text := render(t, s, "/ui/panel", uiBody("item_side_panel", &self.Id, action))
				if strings.Contains(text, "#12") || !strings.Contains(text, "confidential or embargoed") {
					t.Errorf("action %q: %s", action, text)
				}
			}
			if len(api.Linked) != 0 || len(api.Proposed) != 0 {
				t.Error("changed a restricted item")
			}
		})
	}
}

func TestPanel_SimilarityUnavailable(t *testing.T) {
	self := testItem(20, "Crash when saving")
	s, api, _, _ := uiServer(t, self)
	api.SimilarErr = triage.ErrSimilarityUnavailable
	_, text := render(t, s, "/ui/panel", uiBody("item_side_panel", &self.Id, ""))
	if !strings.Contains(text, "can’t compare items") {
		t.Errorf("panel: %s", text)
	}
}

func TestPanel_UnknownItem(t *testing.T) {
	s, _, _, _ := uiServer(t, testItem(20, "Crash when saving"))
	other := uuid.MustParse("0193c9e2-0000-7000-8000-0000000000fe")
	_, text := render(t, s, "/ui/panel", uiBody("item_side_panel", &other, ""))
	if !strings.Contains(text, "can’t be found") {
		t.Errorf("panel: %s", text)
	}
}

func TestPanel_RejectsBadCalls(t *testing.T) {
	self := testItem(20, "Crash when saving")
	s, _, _, _ := uiServer(t, self)
	h := s.Handler()
	for name, tc := range map[string]struct {
		req  *http.Request
		want int
	}{
		"unsigned":   {unsignedPost("/ui/panel", uiBody("item_side_panel", &self.Id, "")), http.StatusUnauthorized},
		"wrong slot": {signedRequest(t, "/ui/panel", uuid.NewString(), uiBody("settings_page", &self.Id, "")), http.StatusBadRequest},
		"no item":    {signedRequest(t, "/ui/panel", uuid.NewString(), uiBody("item_side_panel", nil, "")), http.StatusBadRequest},
		"not JSON":   {signedRequest(t, "/ui/panel", uuid.NewString(), "nope"), http.StatusBadRequest},
	} {
		if rec := serve(h, tc.req); rec.Code != tc.want {
			t.Errorf("%s: status %d, want %d", name, rec.Code, tc.want)
		}
	}
}

func TestSettings_Renders(t *testing.T) {
	s, _, _, _ := uiServer(t, testItem(20, "x"))
	_, text := render(t, s, "/ui/settings", uiBody("settings_page", nil, ""))
	if !strings.Contains(text, "90% similarity") || !strings.Contains(text, "0.1.0") {
		t.Errorf("settings: %s", text)
	}
}

var supportRequest = uuid.MustParse("0193c9e2-0000-7000-8000-0000000000c1")

// requestServer is uiServer with a support request in the project.
func requestServer(t *testing.T) (*Server, *triagetest.Fake, gen.Item, gen.Item) {
	t.Helper()
	s, api, dup, near := uiServer(t, testItem(20, "Crash when saving"))
	api.Requests = map[uuid.UUID]gen.RequestDetail{supportRequest: {
		Request: gen.Request{Id: supportRequest, ProjectId: project, Subject: "Saving crashes the app", ItemIds: []uuid.UUID{}},
		Messages: []gen.RequestMessage{
			{Direction: gen.RequestMessageDirectionIn, BodyMd: "Every time I press save."},
			{Direction: gen.RequestMessageDirectionOut, BodyMd: "Which version?"},
		},
	}}
	return s, api, dup, near
}

func requestBody(requestID *uuid.UUID, action string) string {
	call := map[string]any{
		"action": nil,
		"context": map[string]any{
			"slot": "request_side_panel", "action_id": nil, "item_id": nil, "request_id": requestID,
			"project_id": project, "actor_id": person, "locale": "en",
		},
	}
	if action != "" {
		call["action"] = action
	}
	b, _ := json.Marshal(call)
	return string(b)
}

func TestRequestPanel_ListsItemsThatLookTheSame(t *testing.T) {
	s, api, dup, near := requestServer(t)
	_, text := render(t, s, "/ui/request-panel", requestBody(&supportRequest, ""))
	for _, want := range []string{"#12 App crashes on save", "95% similar", "#13 Saving is slow", "link-" + dup.Id.String(), "link-" + near.Id.String()} {
		if !strings.Contains(text, want) {
			t.Errorf("panel lacks %q: %s", want, text)
		}
	}
	// It compares the subject and what the contact wrote, not the team's replies,
	// and never shows the contact's text.
	if len(api.SimilarTexts) != 1 || api.SimilarTexts[0] != "Saving crashes the app\n\nEvery time I press save." {
		t.Errorf("compared %q", api.SimilarTexts)
	}
	if strings.Contains(text, "Every time") || strings.Contains(text, "Saving crashes") {
		t.Errorf("the panel shows the request's text: %s", text)
	}
	if len(api.RequestLinks) != 0 {
		t.Error("rendering linked something")
	}
}

func TestRequestPanel_LinksAnItemWhenAsked(t *testing.T) {
	s, api, _, near := requestServer(t)
	_, text := render(t, s, "/ui/request-panel", requestBody(&supportRequest, "link-"+near.Id.String()))
	if len(api.RequestLinks) != 1 || api.RequestLinks[0] != [2]uuid.UUID{supportRequest, near.Id} {
		t.Fatalf("linked %v", api.RequestLinks)
	}
	for _, want := range []string{"Linked #13 to this request.", "Linked to this request"} {
		if !strings.Contains(text, want) {
			t.Errorf("panel lacks %q: %s", want, text)
		}
	}
	if strings.Contains(text, "link-"+near.Id.String()) {
		t.Error("the panel still offers to link the linked item")
	}
}

// The action comes from the person's client, so it may name any item.
func TestRequestPanel_RefusesToLinkItemsItDoesNotOffer(t *testing.T) {
	s, api, _, _ := requestServer(t)
	_, text := render(t, s, "/ui/request-panel", requestBody(&supportRequest, "link-0193c9e2-0000-7000-8000-0000000000ff"))
	if !strings.Contains(text, "isn’t among the similar items") || len(api.RequestLinks) != 0 {
		t.Errorf("links %v, panel: %s", api.RequestLinks, text)
	}
}

func TestRequestPanel_NothingSimilarUnavailableAndUnknown(t *testing.T) {
	s, api, _, _ := requestServer(t)
	api.SimilarTo = nil
	if _, text := render(t, s, "/ui/request-panel", requestBody(&supportRequest, "")); !strings.Contains(text, "No items in this project look like this request.") {
		t.Errorf("nothing similar: %s", text)
	}
	api.SimilarErr = triage.ErrSimilarityUnavailable
	if _, text := render(t, s, "/ui/request-panel", requestBody(&supportRequest, "")); !strings.Contains(text, "can’t compare items") {
		t.Errorf("unavailable: %s", text)
	}
	other := uuid.MustParse("0193c9e2-0000-7000-8000-0000000000c2")
	if _, text := render(t, s, "/ui/request-panel", requestBody(&other, "")); !strings.Contains(text, "This request can’t be found.") {
		t.Errorf("unknown: %s", text)
	}
}

func TestRequestPanel_RejectsBadCalls(t *testing.T) {
	s, _, _, _ := requestServer(t)
	h := s.Handler()
	for name, tc := range map[string]struct {
		req  *http.Request
		want int
	}{
		"unsigned":   {unsignedPost("/ui/request-panel", requestBody(&supportRequest, "")), http.StatusUnauthorized},
		"wrong slot": {signedRequest(t, "/ui/request-panel", uuid.NewString(), uiBody("item_side_panel", &supportRequest, "")), http.StatusBadRequest},
		"no request": {signedRequest(t, "/ui/request-panel", uuid.NewString(), requestBody(nil, "")), http.StatusBadRequest},
	} {
		if rec := serve(h, tc.req); rec.Code != tc.want {
			t.Errorf("%s: status %d, want %d", name, rec.Code, tc.want)
		}
	}
}
