package ui

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/meadowboard/app-triage/internal/spectest"
	"github.com/meadowboard/app-triage/internal/triage"
	"github.com/meadowboard/app-triage/locales"
	"github.com/meadowboard/sdk-go/meadowboard/gen"
	"github.com/oapi-codegen/nullable"
)

// pseudo wraps every message in markers, so a test can find text that
// didn't come from the catalogue, and fails on keys the catalogue lacks.
type pseudo struct {
	t   *testing.T
	cat *locales.Catalog
}

func (p pseudo) Format(locale, key string, args map[string]any) string {
	if !p.cat.Has(key) {
		p.t.Errorf("message key %q is not in en.json", key)
	}
	return "⟦" + p.cat.Format(locale, key, args) + "⟧"
}

func catalog(t *testing.T) *locales.Catalog {
	t.Helper()
	c, err := locales.Load()
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// checkTree validates a tree against the specs and checks that all of its
// text is localised and that it is within the host's limits.
func checkTree(t *testing.T, root Node) {
	t.Helper()
	spectest.Validate(t, "AppUiNode", root)
	spectest.Validate(t, "AppUiRender", map[string]any{"tree": root})
	nodes := 0
	var walk func(n Node, depth int)
	walk = func(n Node, depth int) {
		nodes++
		if depth > 8 {
			t.Errorf("tree deeper than 8 levels")
		}
		for name, s := range map[string]string{"title": n.Title, "label": n.Label, "value": n.Value, "text": n.Text} {
			if s != "" && (!strings.HasPrefix(s, "⟦") || !strings.HasSuffix(s, "⟧")) {
				t.Errorf("%s %s %q is not from the catalogue", n.Type, name, s)
			}
		}
		for _, c := range n.Children {
			walk(c, depth+1)
		}
	}
	walk(root, 1)
	if nodes > 200 {
		t.Errorf("tree has %d nodes, more than 200", nodes)
	}
}

func texts(n Node) []string {
	out := []string{n.Title, n.Label, n.Value, n.Text}
	for _, c := range n.Children {
		out = append(out, texts(c)...)
	}
	return out
}

func find(n Node, pred func(Node) bool) []Node {
	var out []Node
	if pred(n) {
		out = append(out, n)
	}
	for _, c := range n.Children {
		out = append(out, find(c, pred)...)
	}
	return out
}

var (
	projectID = uuid.MustParse("0193c9e2-0000-7000-8000-000000000001")
	labelID   = uuid.MustParse("0193c9e2-0000-7000-8000-0000000000b2")
)

func item(n int, title string) gen.Item {
	return gen.Item{
		Id:           uuid.NewSHA1(uuid.NameSpaceOID, []byte(strconv.Itoa(n))),
		ProjectId:    projectID,
		Number:       n,
		Title:        title,
		LabelIds:     []uuid.UUID{},
		EmbargoUntil: nullable.NewNullNullable[time.Time](),
	}
}

func fullPanel() Panel {
	self := item(20, "Crash when saving")
	dup := item(12, "App crashes on save")
	near := item(13, "Saving is slow")
	return Panel{
		Locale: "en",
		Suggestions: &triage.Suggestions{
			Item:      self,
			Duplicate: &triage.Candidate{Item: dup, Score: 0.95},
			Similar:   []triage.Candidate{{Item: dup, Score: 0.95}, {Item: near, Score: 0.84}},
			Labels:    []triage.LabelSuggestion{{Label: gen.Label{Id: labelID, Name: "ui"}, Votes: 3, Of: 4}},
		},
		Proposals: []gen.Proposal{{
			Status: gen.ProposalStatusOpen,
			Mutation: gen.ProposedMutation{Name: gen.ProposedMutationNameAddLabel, Args: map[string]any{
				"item_id": self.Id.String(), "label_id": labelID.String(),
			}},
		}},
		DuplicateMinScore: 0.9,
		Notice:            &Notice{Key: "panel.notice.proposed", Args: map[string]any{"count": 2}},
	}
}

func TestItemPanel_ShowsSuggestions(t *testing.T) {
	cat := catalog(t)
	p := fullPanel()
	tree := ItemPanel(pseudo{t, cat}, p)
	checkTree(t, tree)

	all := strings.Join(texts(tree), "\n")
	for _, want := range []string{
		"#12 App crashes on save", "95% similar", "#13 Saving is slow", "84% similar",
		"Label “ui”", "3 of the 4 most similar items have it", "Waiting for review",
		"Suggested 2 changes for review.",
	} {
		if !strings.Contains(all, want) {
			t.Errorf("panel lacks %q:\n%s", want, all)
		}
	}
	buttons := find(tree, func(n Node) bool { return n.Type == "button" })
	if len(buttons) != 2 {
		t.Fatalf("buttons = %+v, want one to mark #12 and one to check again", buttons)
	}
	if id, ok := ParseDuplicateAction(buttons[0].Action); !ok || id != p.Suggestions.Similar[0].Item.Id {
		t.Errorf("first button action = %q", buttons[0].Action)
	}
	if buttons[1].Action != ActionRetriage {
		t.Errorf("last button action = %q", buttons[1].Action)
	}
}

func TestItemPanel_LinkedDuplicateHasNoButton(t *testing.T) {
	p := fullPanel()
	s := p.Suggestions
	p.Links = []gen.ItemLink{{FromItemId: s.Similar[0].Item.Id, ToItemId: s.Item.Id, Kind: gen.ItemLinkKindDuplicates}}
	tree := ItemPanel(pseudo{t, catalog(t)}, p)
	checkTree(t, tree)
	if n := len(find(tree, func(n Node) bool { return strings.HasPrefix(n.Action, "dup-") })); n != 0 {
		t.Errorf("%d duplicate buttons for an item already linked", n)
	}
	if !strings.Contains(strings.Join(texts(tree), "\n"), "Marked as duplicate") {
		t.Error("no badge for the existing link")
	}
}

func TestItemPanel_States(t *testing.T) {
	cat := catalog(t)
	empty := &triage.Suggestions{Item: item(20, "x")}
	for name, tc := range map[string]struct {
		panel Panel
		want  string
	}{
		"restricted":  {Panel{Locale: "en", Restricted: true, Suggestions: fullPanel().Suggestions}, "doesn’t look at confidential"},
		"unavailable": {Panel{Locale: "en", Unavailable: true}, "can’t compare items"},
		"nothing":     {Panel{Locale: "en", Suggestions: empty}, "No similar items"},
	} {
		t.Run(name, func(t *testing.T) {
			tree := ItemPanel(pseudo{t, cat}, tc.panel)
			checkTree(t, tree)
			all := strings.Join(texts(tree), "\n")
			if !strings.Contains(all, tc.want) {
				t.Errorf("panel lacks %q:\n%s", tc.want, all)
			}
			if name == "restricted" && strings.Contains(all, "#12") {
				t.Errorf("a restricted item's panel lists other items:\n%s", all)
			}
		})
	}
}

func TestItemPanel_ListsAtMostFiveItems(t *testing.T) {
	p := fullPanel()
	p.Suggestions.Similar = nil
	for i := range 12 {
		p.Suggestions.Similar = append(p.Suggestions.Similar, triage.Candidate{Item: item(30+i, strings.Repeat("long title ", 40)), Score: 0.99})
	}
	tree := ItemPanel(pseudo{t, catalog(t)}, p)
	checkTree(t, tree)
	if n := len(find(tree, func(n Node) bool { return strings.HasPrefix(n.Action, "dup-") })); n != 5 {
		t.Errorf("%d candidates, want 5", n)
	}
}

func TestSettingsPage(t *testing.T) {
	tree := SettingsPage(pseudo{t, catalog(t)}, "en", triage.DefaultSettings, "en", "0.1.0")
	checkTree(t, tree)
	all := strings.Join(texts(tree), "\n")
	for _, want := range []string{"90% similarity", "80% similarity", "10 items", "3 items", "0.1.0"} {
		if !strings.Contains(all, want) {
			t.Errorf("settings lack %q:\n%s", want, all)
		}
	}
}

func TestParseDuplicateAction(t *testing.T) {
	id := uuid.MustParse("0193c9e2-0000-7000-8000-000000000012")
	if got, ok := ParseDuplicateAction(DuplicateAction(id)); !ok || got != id {
		t.Errorf("round trip: %v %v", got, ok)
	}
	for _, bad := range []string{"retriage", "dup-", "dup-nope", "dup-0193C9E2-0000-7000-8000-000000000012", "dup-{0193c9e2-0000-7000-8000-000000000012}"} {
		if _, ok := ParseDuplicateAction(bad); ok {
			t.Errorf("%q parsed", bad)
		}
	}
}

func TestClip(t *testing.T) {
	for _, tc := range []struct {
		in   string
		n    int
		want string
	}{
		{"short", 10, "short"},
		{"žluťoučký kůň", 6, "žluťo…"},
		{"word and more", 6, "word…"},
	} {
		if got := clip(tc.in, tc.n); got != tc.want {
			t.Errorf("clip(%q, %d) = %q, want %q", tc.in, tc.n, got, tc.want)
		}
	}
}
