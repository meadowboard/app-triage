// Package triagetest provides an in-memory Meadowboard API for tests of
// code that uses triage.API.
package triagetest

import (
	"context"
	"sync"

	"github.com/google/uuid"
	"github.com/meadowboard/sdk-go/meadowboard"
	"github.com/meadowboard/sdk-go/meadowboard/gen"
	"github.com/meadowboard/sdk-go/mutations"
)

// ErrNotFound is what the fake answers for an unknown item, as the API
// does.
var ErrNotFound = &meadowboard.Problem{Status: 404, ReasonKey: "item.not_found"}

// ErrRequestNotFound is what the fake answers for an unknown request.
var ErrRequestNotFound = &meadowboard.Problem{Status: 404, ReasonKey: "request.not_found"}

// Fake implements triage.API in memory.
type Fake struct {
	mu sync.Mutex

	Items      map[uuid.UUID]gen.ItemDetail
	SimilarTo  []gen.SimilarItem
	SimilarErr error
	Labels     []gen.Label
	Previous   []gen.Proposal

	// Recorded calls.
	Proposed    []mutations.Proposal
	Linked      []gen.ItemLink
	ProjectGets int

	// LinkStatus is what Link and LinkRequest answer.
	LinkStatus gen.MutationResultStatus

	// Requests the fake holds, and what SimilarToText was asked for.
	Requests     map[uuid.UUID]gen.RequestDetail
	SimilarTexts []string
	// RequestLinks are the recorded LinkRequest calls, request then item.
	RequestLinks [][2]uuid.UUID
}

// New returns a fake holding item, whose similar items are similar.
func New(item gen.Item, similar ...gen.SimilarItem) *Fake {
	return &Fake{
		Items:      map[uuid.UUID]gen.ItemDetail{item.Id: {Item: item, Links: []gen.ItemLink{}, Attachments: []gen.Attachment{}}},
		SimilarTo:  similar,
		LinkStatus: gen.MutationResultStatusApplied,
	}
}

// Item implements triage.API.
func (f *Fake) Item(_ context.Context, id uuid.UUID) (*gen.ItemDetail, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	d, ok := f.Items[id]
	if !ok {
		return nil, ErrNotFound
	}
	return &d, nil
}

// Similar implements triage.API.
func (f *Fake) Similar(_ context.Context, _ gen.Item, minScore float32, limit int) ([]gen.SimilarItem, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.SimilarErr != nil {
		return nil, f.SimilarErr
	}
	var out []gen.SimilarItem
	for _, s := range f.SimilarTo {
		if s.Score >= minScore && len(out) < limit {
			out = append(out, s)
		}
	}
	return out, nil
}

// Project implements triage.API.
func (f *Fake) Project(_ context.Context, id uuid.UUID) (*gen.ProjectDetail, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ProjectGets++
	return &gen.ProjectDetail{Project: gen.Project{Id: id}, Labels: f.Labels}, nil
}

// Proposals implements triage.API.
func (f *Fake) Proposals(context.Context, uuid.UUID) ([]gen.Proposal, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]gen.Proposal(nil), f.Previous...), nil
}

// Propose implements triage.API.
func (f *Fake) Propose(_ context.Context, p mutations.Proposal) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Proposed = append(f.Proposed, p)
	return nil
}

// Link implements triage.API. An applied link is added to the item.
func (f *Fake) Link(_ context.Context, from, to uuid.UUID) (gen.MutationResultStatus, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	l := gen.ItemLink{FromItemId: from, ToItemId: to, Kind: gen.ItemLinkKindDuplicates}
	f.Linked = append(f.Linked, l)
	if f.LinkStatus == gen.MutationResultStatusApplied {
		if d, ok := f.Items[from]; ok {
			d.Links = append(d.Links, l)
			f.Items[from] = d
		}
	}
	return f.LinkStatus, nil
}

// Request implements triage.API.
func (f *Fake) Request(_ context.Context, id uuid.UUID) (*gen.RequestDetail, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	d, ok := f.Requests[id]
	if !ok {
		return nil, ErrRequestNotFound
	}
	return &d, nil
}

// SimilarToText implements triage.API with the same similar items as
// Similar.
func (f *Fake) SimilarToText(ctx context.Context, _ uuid.UUID, text string, minScore float32, limit int) ([]gen.SimilarItem, error) {
	f.mu.Lock()
	f.SimilarTexts = append(f.SimilarTexts, text)
	f.mu.Unlock()
	return f.Similar(ctx, gen.Item{}, minScore, limit)
}

// LinkRequest implements triage.API. An applied link is added to the
// request.
func (f *Fake) LinkRequest(_ context.Context, requestID, itemID uuid.UUID) (gen.MutationResultStatus, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.RequestLinks = append(f.RequestLinks, [2]uuid.UUID{requestID, itemID})
	if f.LinkStatus == gen.MutationResultStatusApplied {
		if d, ok := f.Requests[requestID]; ok {
			d.Request.ItemIds = append(d.Request.ItemIds, itemID)
			f.Requests[requestID] = d
		}
	}
	return f.LinkStatus, nil
}
