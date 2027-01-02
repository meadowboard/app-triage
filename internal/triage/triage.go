// Package triage decides what to suggest for an item: a likely duplicate
// and labels that similar items carry. It proposes each suggestion for a
// person to review and never applies one itself.
package triage

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/meadowboard/sdk-go/meadowboard"
	"github.com/meadowboard/sdk-go/meadowboard/gen"
	"github.com/meadowboard/sdk-go/mutations"
)

// ErrSimilarityUnavailable means the workspace has no embedding provider,
// or is still embedding its items for a new model.
var ErrSimilarityUnavailable = errors.New("triage: similarity search is unavailable")

// API is what triage needs from the Meadowboard API. SDK implements it
// with the public API; tests use a fake.
type API interface {
	// Item returns an item with its links.
	Item(ctx context.Context, id uuid.UUID) (*gen.ItemDetail, error)
	// Similar returns the items of the project closest to the item, at or
	// above minScore, closest first. It returns ErrSimilarityUnavailable
	// when the server can't compare items.
	Similar(ctx context.Context, item gen.Item, minScore float32, limit int) ([]gen.SimilarItem, error)
	// Project returns a project with its labels.
	Project(ctx context.Context, id uuid.UUID) (*gen.ProjectDetail, error)
	// Proposals returns every proposal the app made for the item.
	Proposals(ctx context.Context, itemID uuid.UUID) ([]gen.Proposal, error)
	// Propose creates a proposal for a person to review.
	Propose(ctx context.Context, p mutations.Proposal) error
	// Link marks from as a duplicate of to. The server applies it, or
	// turns it into a proposal when its policy for the app says so.
	Link(ctx context.Context, from, to uuid.UUID) (gen.MutationResultStatus, error)
	// Request returns a request with its conversation.
	Request(ctx context.Context, id uuid.UUID) (*gen.RequestDetail, error)
	// SimilarToText returns the items of the project closest to text, as
	// Similar does for an item.
	SimilarToText(ctx context.Context, project uuid.UUID, text string, minScore float32, limit int) ([]gen.SimilarItem, error)
	// LinkRequest records that item tracks the work the request needs.
	LinkRequest(ctx context.Context, requestID, itemID uuid.UUID) (gen.MutationResultStatus, error)
}

// Settings tune the suggestions.
type Settings struct {
	// DuplicateMinScore is the similarity at or above which the closest
	// item is proposed as a duplicate.
	DuplicateMinScore float32
	// LabelMinScore is the similarity at or above which an item counts as
	// a neighbour whose labels may be suggested.
	LabelMinScore float32
	// LabelNeighbours is how many of the closest items are considered for
	// labels.
	LabelNeighbours int
	// LabelMinVotes is how many neighbours must carry a label, and more
	// than half of them must, for it to be suggested.
	LabelMinVotes int
}

// DefaultSettings are the settings used when none are configured.
var DefaultSettings = Settings{
	DuplicateMinScore: 0.9,
	LabelMinScore:     0.8,
	LabelNeighbours:   10,
	LabelMinVotes:     3,
}

// Messages formats the text of proposals.
type Messages interface {
	Format(locale, key string, args map[string]any) string
}

// Triager makes the suggestions.
type Triager struct {
	API      API
	Settings Settings
	Messages Messages
	// Locale is the language of proposal rationales, which reviewers
	// read in the Meadowboard client.
	Locale string
	// Now returns the current time; restricted items are judged by it.
	Now func() time.Time
}

// Candidate is an item similar to the triaged one.
type Candidate struct {
	Item  gen.Item
	Score float32
}

// LabelSuggestion is a label that most of the closest items carry.
type LabelSuggestion struct {
	Label gen.Label
	// Votes of Of neighbours carry the label.
	Votes, Of int
}

// Suggestions are what triage found for an item.
type Suggestions struct {
	Item gen.Item
	// Duplicate is the closest item when it scores at least
	// DuplicateMinScore, or nil.
	Duplicate *Candidate
	// Similar are the closest items at or above the lower of the two
	// thresholds, closest first.
	Similar []Candidate
	// Labels the item doesn't have yet, most votes first.
	Labels []LabelSuggestion
}

// Restricted reports whether an item is confidential or under embargo at
// now. Triage never looks at or shows restricted items: who may see them
// depends on explicit access the app can't check.
func Restricted(it gen.Item, now time.Time) bool {
	if it.Confidential {
		return true
	}
	until, err := it.EmbargoUntil.Get()
	return err == nil && until.After(now)
}

// Analyze finds the suggestions for item without changing anything.
func (t *Triager) Analyze(ctx context.Context, item gen.Item) (*Suggestions, error) {
	s := t.Settings
	now := t.Now()
	out := &Suggestions{Item: item}
	if Restricted(item, now) {
		return out, nil
	}
	minScore := min(s.DuplicateMinScore, s.LabelMinScore)
	limit := max(s.LabelNeighbours, 5)
	results, err := t.API.Similar(ctx, item, minScore, limit)
	if err != nil {
		return nil, err
	}
	var neighbours []gen.Item
	for _, r := range results {
		// Check what the server should have done already: the same project,
		// not the item itself, at or above the threshold.
		if r.Item.Id == item.Id || r.Item.ProjectId != item.ProjectId || r.Score < minScore || Restricted(r.Item, now) {
			continue
		}
		out.Similar = append(out.Similar, Candidate{Item: r.Item, Score: r.Score})
		if r.Score >= s.LabelMinScore && len(neighbours) < s.LabelNeighbours {
			neighbours = append(neighbours, r.Item)
		}
	}
	slices.SortStableFunc(out.Similar, func(a, b Candidate) int {
		switch {
		case a.Score > b.Score:
			return -1
		case a.Score < b.Score:
			return 1
		}
		return 0
	})
	if len(out.Similar) > 0 && out.Similar[0].Score >= s.DuplicateMinScore {
		best := out.Similar[0]
		out.Duplicate = &best
	}
	if len(neighbours) > 0 {
		labels, err := t.suggestLabels(ctx, item, neighbours)
		if err != nil {
			return nil, err
		}
		out.Labels = labels
	}
	return out, nil
}

func (t *Triager) suggestLabels(ctx context.Context, item gen.Item, neighbours []gen.Item) ([]LabelSuggestion, error) {
	votes := map[uuid.UUID]int{}
	for _, n := range neighbours {
		for _, id := range uniq(n.LabelIds) {
			votes[id]++
		}
	}
	for _, id := range item.LabelIds {
		delete(votes, id)
	}
	var winners []uuid.UUID
	for id, v := range votes {
		if v >= t.Settings.LabelMinVotes && 2*v > len(neighbours) {
			winners = append(winners, id)
		}
	}
	if len(winners) == 0 {
		return nil, nil
	}
	project, err := t.API.Project(ctx, item.ProjectId)
	if err != nil {
		return nil, err
	}
	var out []LabelSuggestion
	for _, l := range project.Labels {
		if slices.Contains(winners, l.Id) {
			out = append(out, LabelSuggestion{Label: l, Votes: votes[l.Id], Of: len(neighbours)})
		}
	}
	slices.SortStableFunc(out, func(a, b LabelSuggestion) int {
		if a.Votes != b.Votes {
			return b.Votes - a.Votes
		}
		return strings.Compare(a.Label.Name, b.Label.Name)
	})
	return out, nil
}

func uniq(ids []uuid.UUID) []uuid.UUID {
	out := slices.Clone(ids)
	slices.SortFunc(out, func(a, b uuid.UUID) int { return strings.Compare(a.String(), b.String()) })
	return slices.Compact(out)
}

// Outcome says what Triage did for an item.
type Outcome struct {
	Suggestions *Suggestions
	// Proposed counts the new proposals.
	Proposed int
}

// Triage analyses an item and proposes each suggestion that isn't on the
// item yet and that the app hasn't proposed before. A suggestion a person
// already rejected is not proposed again.
func (t *Triager) Triage(ctx context.Context, itemID uuid.UUID) (*Outcome, error) {
	detail, err := t.API.Item(ctx, itemID)
	if err != nil {
		return nil, err
	}
	item := detail.Item
	sug, err := t.Analyze(ctx, item)
	if err != nil {
		return nil, err
	}
	out := &Outcome{Suggestions: sug}
	if sug.Duplicate == nil && len(sug.Labels) == 0 {
		return out, nil
	}
	previous, err := t.API.Proposals(ctx, item.Id)
	if err != nil {
		return nil, err
	}

	if d := sug.Duplicate; d != nil && !Linked(detail.Links, item.Id, d.Item.Id) && len(LinkProposals(previous, item.Id, d.Item.Id)) == 0 {
		err := t.API.Propose(ctx, mutations.Proposal{
			Name: mutations.NameLinkItems,
			Args: gen.LinkItemsArgs{FromItemId: item.Id, ToItemId: d.Item.Id, Kind: gen.LinkItemsArgsKindDuplicates},
			Rationale: t.Messages.Format(t.Locale, "proposal.duplicate", map[string]any{
				"number":       item.Number,
				"other_number": d.Item.Number,
				"other_title":  d.Item.Title,
				"score":        Percent(t.Locale, d.Score),
			}),
		})
		if err != nil {
			return out, fmt.Errorf("propose duplicate: %w", err)
		}
		out.Proposed++
	}
	for _, l := range sug.Labels {
		if len(LabelProposals(previous, item.Id, l.Label.Id)) > 0 {
			continue
		}
		err := t.API.Propose(ctx, mutations.Proposal{
			Name: mutations.NameAddLabel,
			Args: gen.AddLabelArgs{ItemId: item.Id, LabelId: l.Label.Id},
			Rationale: t.Messages.Format(t.Locale, "proposal.label", map[string]any{
				"label": l.Label.Name,
				"votes": l.Votes,
				"of":    l.Of,
			}),
		})
		if err != nil {
			return out, fmt.Errorf("propose label: %w", err)
		}
		out.Proposed++
	}
	return out, nil
}

// Linked reports whether a and b are linked as duplicates, in either
// direction.
func Linked(links []gen.ItemLink, a, b uuid.UUID) bool {
	for _, l := range links {
		if l.Kind == gen.ItemLinkKindDuplicates &&
			(l.FromItemId == a && l.ToItemId == b || l.FromItemId == b && l.ToItemId == a) {
			return true
		}
	}
	return false
}

// LinkProposals returns the proposals, in their order, that link a and b
// as duplicates in either direction.
func LinkProposals(ps []gen.Proposal, a, b uuid.UUID) []gen.Proposal {
	var out []gen.Proposal
	for _, p := range ps {
		if p.Mutation.Name != gen.ProposedMutationNameLinkItems || arg(p, "kind") != string(gen.LinkItemsArgsKindDuplicates) {
			continue
		}
		from, to := argID(p, "from_item_id"), argID(p, "to_item_id")
		if from == a && to == b || from == b && to == a {
			out = append(out, p)
		}
	}
	return out
}

// LabelProposals returns the proposals, in their order, that add the
// label to the item.
func LabelProposals(ps []gen.Proposal, item, label uuid.UUID) []gen.Proposal {
	var out []gen.Proposal
	for _, p := range ps {
		if p.Mutation.Name == gen.ProposedMutationNameAddLabel && argID(p, "item_id") == item && argID(p, "label_id") == label {
			out = append(out, p)
		}
	}
	return out
}

func arg(p gen.Proposal, key string) string {
	s, _ := p.Mutation.Args[key].(string)
	return s
}

func argID(p gen.Proposal, key string) uuid.UUID {
	id, err := uuid.Parse(arg(p, key))
	if err != nil {
		return uuid.Nil
	}
	return id
}

// IsUnavailable reports whether err means similarity search can't run now.
func IsUnavailable(err error) bool {
	if errors.Is(err, ErrSimilarityUnavailable) {
		return true
	}
	var p *meadowboard.Problem
	return errors.As(err, &p) && p.ReasonKey == "search.embeddings_unavailable"
}

// maxRequestText bounds the text of a request that is compared with
// items, in characters: the subject and the start of what the contact
// wrote are what say what it is about.
const maxRequestText = 2000

// RequestText is what a request is compared with items by: its subject
// and the contact's messages, oldest first.
func RequestText(d *gen.RequestDetail) string {
	parts := []string{d.Request.Subject}
	for _, m := range d.Messages {
		if m.Direction == gen.RequestMessageDirectionIn {
			parts = append(parts, m.BodyMd)
		}
	}
	r := []rune(strings.Join(parts, "\n\n"))
	if len(r) > maxRequestText {
		r = r[:maxRequestText]
	}
	return string(r)
}

// MaxRequestCandidates bounds the items suggested for a request.
const MaxRequestCandidates = 5

// AnalyzeRequest returns the items of the request's project that look
// like what it is about, closest first: at or above LabelMinScore, the
// lower threshold, because a person decides whether to link one. It
// never returns a restricted item.
func (t *Triager) AnalyzeRequest(ctx context.Context, d *gen.RequestDetail) ([]Candidate, error) {
	minScore := min(t.Settings.DuplicateMinScore, t.Settings.LabelMinScore)
	results, err := t.API.SimilarToText(ctx, d.Request.ProjectId, RequestText(d), minScore, MaxRequestCandidates)
	if err != nil {
		return nil, err
	}
	now := t.Now()
	var out []Candidate
	for _, r := range results {
		if r.Item.ProjectId != d.Request.ProjectId || r.Score < minScore || Restricted(r.Item, now) {
			continue
		}
		out = append(out, Candidate{Item: r.Item, Score: r.Score})
	}
	slices.SortStableFunc(out, func(a, b Candidate) int {
		switch {
		case a.Score > b.Score:
			return -1
		case a.Score < b.Score:
			return 1
		}
		return 0
	})
	return out[:min(len(out), MaxRequestCandidates)], nil
}
