package triage

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/meadowboard/app-triage/locales"
	"github.com/meadowboard/sdk-go/meadowboard/gen"
	"github.com/meadowboard/sdk-go/mutations"
	"github.com/oapi-codegen/nullable"
)

var now = time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)

var (
	project = uuid.MustParse("0193c9e2-0000-7000-8000-000000000001")
	bugID   = uuid.MustParse("0193c9e2-0000-7000-8000-0000000000b1")
	uiID    = uuid.MustParse("0193c9e2-0000-7000-8000-0000000000b2")
)

func item(n int, title string, labels ...uuid.UUID) gen.Item {
	return gen.Item{
		Id:           uuid.MustParse("0193c9e2-0000-7000-8000-1" + leftPad(n)),
		ProjectId:    project,
		Number:       n,
		Title:        title,
		LabelIds:     append([]uuid.UUID{}, labels...),
		EmbargoUntil: nullable.NewNullNullable[time.Time](),
	}
}

func leftPad(n int) string {
	s := "00000000000" + itoa(n)
	return s[len(s)-11:]
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

// fakeAPI is an in-memory Meadowboard for triage.
type fakeAPI struct {
	items      map[uuid.UUID]gen.ItemDetail
	similar    []gen.SimilarItem
	similarErr error
	labels     []gen.Label
	proposals  []gen.Proposal
	proposed   []mutations.Proposal
	projectGet int
}

func newFake(new gen.Item, similar ...gen.SimilarItem) *fakeAPI {
	return &fakeAPI{
		items:   map[uuid.UUID]gen.ItemDetail{new.Id: {Item: new}},
		similar: similar,
		labels: []gen.Label{
			{Id: bugID, ProjectId: project, Name: "bug"},
			{Id: uiID, ProjectId: project, Name: "ui"},
		},
	}
}

func (f *fakeAPI) Item(_ context.Context, id uuid.UUID) (*gen.ItemDetail, error) {
	d, ok := f.items[id]
	if !ok {
		return nil, errors.New("item.not_found")
	}
	return &d, nil
}

func (f *fakeAPI) Similar(_ context.Context, _ gen.Item, minScore float32, limit int) ([]gen.SimilarItem, error) {
	if f.similarErr != nil {
		return nil, f.similarErr
	}
	var out []gen.SimilarItem
	for _, s := range f.similar {
		if s.Score >= minScore && len(out) < limit {
			out = append(out, s)
		}
	}
	return out, nil
}

func (f *fakeAPI) Project(_ context.Context, id uuid.UUID) (*gen.ProjectDetail, error) {
	f.projectGet++
	return &gen.ProjectDetail{Project: gen.Project{Id: id}, Labels: f.labels}, nil
}

func (f *fakeAPI) Proposals(context.Context, uuid.UUID) ([]gen.Proposal, error) {
	return f.proposals, nil
}

func (f *fakeAPI) Propose(_ context.Context, p mutations.Proposal) error {
	f.proposed = append(f.proposed, p)
	return nil
}

func newTriager(t *testing.T, api API) *Triager {
	t.Helper()
	cat, err := locales.Load()
	if err != nil {
		t.Fatal(err)
	}
	return &Triager{API: api, Settings: DefaultSettings, Messages: cat, Locale: "en", Now: func() time.Time { return now }}
}

func sim(it gen.Item, score float32) gen.SimilarItem { return gen.SimilarItem{Item: it, Score: score} }

func TestTriage_ProposesTheClosestItemAsDuplicate(t *testing.T) {
	newItem := item(20, "Crash when saving")
	old := item(12, "App crashes on save")
	api := newFake(newItem, sim(old, 0.95), sim(item(13, "Saving is slow"), 0.91))
	out, err := newTriager(t, api).Triage(context.Background(), newItem.Id)
	if err != nil {
		t.Fatal(err)
	}
	if out.Proposed != 1 || len(api.proposed) != 1 {
		t.Fatalf("proposed %d, want 1", len(api.proposed))
	}
	p := api.proposed[0]
	args, ok := p.Args.(gen.LinkItemsArgs)
	if p.Name != mutations.NameLinkItems || !ok {
		t.Fatalf("proposed %s %T", p.Name, p.Args)
	}
	if args.FromItemId != newItem.Id || args.ToItemId != old.Id || args.Kind != gen.LinkItemsArgsKindDuplicates {
		t.Errorf("args = %+v", args)
	}
	want := "#20 looks like a duplicate of #12 “App crashes on save” (95% similar)."
	if p.Rationale != want {
		t.Errorf("rationale = %q, want %q", p.Rationale, want)
	}
}

func TestTriage_NothingCloseEnough(t *testing.T) {
	newItem := item(20, "Crash when saving")
	api := newFake(newItem, sim(item(12, "Something else"), 0.85))
	out, err := newTriager(t, api).Triage(context.Background(), newItem.Id)
	if err != nil {
		t.Fatal(err)
	}
	if len(api.proposed) != 0 || out.Suggestions.Duplicate != nil {
		t.Errorf("proposed %v", api.proposed)
	}
	if len(out.Suggestions.Similar) != 1 {
		t.Errorf("similar = %v, want the item at 0.85 listed", out.Suggestions.Similar)
	}
}

func TestTriage_SuggestsLabelsMostNeighboursCarry(t *testing.T) {
	newItem := item(20, "Button misaligned")
	api := newFake(newItem,
		sim(item(1, "a", bugID, uiID), 0.88),
		sim(item(2, "b", uiID), 0.87),
		sim(item(3, "c", uiID, uiID), 0.86), // a repeated id counts once
		sim(item(4, "d", bugID), 0.85),
		sim(item(5, "e"), 0.79), // below the label threshold
	)
	out, err := newTriager(t, api).Triage(context.Background(), newItem.Id)
	if err != nil {
		t.Fatal(err)
	}
	// ui: 3 of 4 neighbours. bug: 2 of 4, not enough votes and not a majority.
	if len(api.proposed) != 1 {
		t.Fatalf("proposed %d, want 1: %+v", len(api.proposed), api.proposed)
	}
	p := api.proposed[0]
	args, ok := p.Args.(gen.AddLabelArgs)
	if p.Name != mutations.NameAddLabel || !ok || args.ItemId != newItem.Id || args.LabelId != uiID {
		t.Fatalf("proposed %s %+v", p.Name, p.Args)
	}
	if want := "3 of the 4 most similar items have the label “ui”."; p.Rationale != want {
		t.Errorf("rationale = %q, want %q", p.Rationale, want)
	}
	if out.Suggestions.Labels[0].Votes != 3 || out.Suggestions.Labels[0].Of != 4 {
		t.Errorf("label suggestion = %+v", out.Suggestions.Labels[0])
	}
}

func TestTriage_SkipsLabelsTheItemHas(t *testing.T) {
	newItem := item(20, "Button misaligned", uiID)
	api := newFake(newItem,
		sim(item(1, "a", uiID), 0.88), sim(item(2, "b", uiID), 0.87), sim(item(3, "c", uiID), 0.86))
	if _, err := newTriager(t, api).Triage(context.Background(), newItem.Id); err != nil {
		t.Fatal(err)
	}
	if len(api.proposed) != 0 || api.projectGet != 0 {
		t.Errorf("proposed %+v", api.proposed)
	}
}

func TestTriage_DoesNotProposeTwice(t *testing.T) {
	newItem := item(20, "Crash when saving")
	old := item(12, "App crashes on save")
	for name, setup := range map[string]func(*fakeAPI){
		"already linked the other way": func(f *fakeAPI) {
			d := f.items[newItem.Id]
			d.Links = []gen.ItemLink{{FromItemId: old.Id, ToItemId: newItem.Id, Kind: gen.ItemLinkKindDuplicates}}
			f.items[newItem.Id] = d
		},
		"proposed before and rejected": func(f *fakeAPI) {
			f.proposals = []gen.Proposal{{
				Status: gen.ProposalStatusRejected,
				Mutation: gen.ProposedMutation{Name: gen.ProposedMutationNameLinkItems, Args: map[string]any{
					"from_item_id": strings.ToUpper(newItem.Id.String()), "to_item_id": old.Id.String(), "kind": "duplicates",
				}},
			}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			api := newFake(newItem, sim(old, 0.95))
			setup(api)
			if _, err := newTriager(t, api).Triage(context.Background(), newItem.Id); err != nil {
				t.Fatal(err)
			}
			if len(api.proposed) != 0 {
				t.Errorf("proposed %+v", api.proposed)
			}
		})
	}

	t.Run("label proposed before", func(t *testing.T) {
		labelled := item(20, "Button misaligned")
		api := newFake(labelled, sim(item(1, "a", uiID), 0.88), sim(item(2, "b", uiID), 0.87), sim(item(3, "c", uiID), 0.86))
		api.proposals = []gen.Proposal{{Mutation: gen.ProposedMutation{Name: gen.ProposedMutationNameAddLabel, Args: map[string]any{
			"item_id": labelled.Id.String(), "label_id": uiID.String(),
		}}}}
		if _, err := newTriager(t, api).Triage(context.Background(), labelled.Id); err != nil {
			t.Fatal(err)
		}
		if len(api.proposed) != 0 {
			t.Errorf("proposed %+v", api.proposed)
		}
	})
}

// Restricted items must never be suggested or shown: who may see them
// depends on explicit access that the app can't check (AGENTS.md rule 8).
func TestTriage_NeverUsesRestrictedItems(t *testing.T) {
	confidential := item(12, "Secret crash")
	confidential.Confidential = true
	embargoed := item(13, "Embargoed crash")
	embargoed.EmbargoUntil = nullable.NewNullableWithValue(now.Add(time.Hour))
	ended := item(14, "Old embargo", uiID)
	ended.EmbargoUntil = nullable.NewNullableWithValue(now.Add(-time.Hour))

	newItem := item(20, "Crash")
	api := newFake(newItem, sim(confidential, 0.99), sim(embargoed, 0.98), sim(ended, 0.80))
	out, err := newTriager(t, api).Triage(context.Background(), newItem.Id)
	if err != nil {
		t.Fatal(err)
	}
	if len(api.proposed) != 0 {
		t.Errorf("proposed %+v", api.proposed)
	}
	if len(out.Suggestions.Similar) != 1 || out.Suggestions.Similar[0].Item.Id != ended.Id {
		t.Errorf("similar = %+v, want only the item whose embargo ended", out.Suggestions.Similar)
	}

	t.Run("a restricted item is not triaged", func(t *testing.T) {
		secret := item(21, "Secret")
		secret.Confidential = true
		api := newFake(secret, sim(item(12, "x"), 0.99))
		out, err := newTriager(t, api).Triage(context.Background(), secret.Id)
		if err != nil {
			t.Fatal(err)
		}
		if len(api.proposed) != 0 || len(out.Suggestions.Similar) != 0 {
			t.Errorf("triaged a confidential item: %+v", out.Suggestions)
		}
	})
}

func TestTriage_IgnoresOtherProjectsAndItself(t *testing.T) {
	newItem := item(20, "Crash")
	elsewhere := item(12, "Crash")
	elsewhere.ProjectId = uuid.MustParse("0193c9e2-0000-7000-8000-000000000002")
	api := newFake(newItem, sim(newItem, 1), sim(elsewhere, 0.99))
	out, err := newTriager(t, api).Triage(context.Background(), newItem.Id)
	if err != nil {
		t.Fatal(err)
	}
	if len(api.proposed) != 0 || len(out.Suggestions.Similar) != 0 {
		t.Errorf("suggestions = %+v", out.Suggestions)
	}
}

func TestTriage_SimilarityUnavailable(t *testing.T) {
	newItem := item(20, "Crash")
	api := newFake(newItem)
	api.similarErr = ErrSimilarityUnavailable
	_, err := newTriager(t, api).Triage(context.Background(), newItem.Id)
	if !IsUnavailable(err) {
		t.Errorf("err = %v, want unavailable", err)
	}
}

func TestPercent(t *testing.T) {
	for _, tc := range []struct {
		locale string
		score  float32
		want   string
	}{
		{"en", 0.954, "95%"},
		{"cs", 0.91, "91 %"},
		{"de", 0.9, "90 %"},
		{"not a locale", 0.5, "50%"},
	} {
		if got := Percent(tc.locale, tc.score); got != tc.want {
			t.Errorf("Percent(%q, %v) = %q, want %q", tc.locale, tc.score, got, tc.want)
		}
	}
}
