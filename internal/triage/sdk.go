package triage

import (
	"context"
	"fmt"
	"sync"

	"github.com/google/uuid"
	"github.com/meadowboard/sdk-go/meadowboard"
	"github.com/meadowboard/sdk-go/meadowboard/gen"
	"github.com/meadowboard/sdk-go/mutations"
	"github.com/oapi-codegen/nullable"
)

// SDK implements API with the public API through the Go SDK, as the app
// itself (a token from its client credentials).
type SDK struct {
	Client *meadowboard.Client
	Submit *mutations.Submitter

	mu sync.Mutex
	me uuid.UUID
}

// NewSDK returns an SDK API for client.
func NewSDK(client *meadowboard.Client) *SDK {
	return &SDK{Client: client, Submit: &mutations.Submitter{Client: client}}
}

// Item implements API.
func (s *SDK) Item(ctx context.Context, id uuid.UUID) (*gen.ItemDetail, error) {
	res, err := s.Client.GetItemWithResponse(ctx, id)
	if err == nil {
		err = meadowboard.CheckResponse(res.HTTPResponse, res.Body)
	}
	if err != nil {
		return nil, err
	}
	if res.JSON200 == nil {
		return nil, fmt.Errorf("get item: unexpected response %s", res.Status())
	}
	return res.JSON200, nil
}

// Similar implements API.
func (s *SDK) Similar(ctx context.Context, item gen.Item, minScore float32, limit int) ([]gen.SimilarItem, error) {
	id, project := item.Id, item.ProjectId
	res, err := s.Client.FindSimilarItemsWithResponse(ctx, gen.FindSimilarItemsJSONRequestBody{
		ItemId:   &id,
		Project:  &project,
		MinScore: &minScore,
		Limit:    &limit,
	})
	if err == nil {
		err = meadowboard.CheckResponse(res.HTTPResponse, res.Body)
	}
	if IsUnavailable(err) {
		return nil, fmt.Errorf("%w: %w", ErrSimilarityUnavailable, err)
	}
	if err != nil {
		return nil, err
	}
	if res.JSON200 == nil {
		return nil, fmt.Errorf("find similar items: unexpected response %s", res.Status())
	}
	return res.JSON200.Results, nil
}

// Project implements API.
func (s *SDK) Project(ctx context.Context, id uuid.UUID) (*gen.ProjectDetail, error) {
	res, err := s.Client.GetProjectWithResponse(ctx, id)
	if err == nil {
		err = meadowboard.CheckResponse(res.HTTPResponse, res.Body)
	}
	if err != nil {
		return nil, err
	}
	if res.JSON200 == nil {
		return nil, fmt.Errorf("get project: unexpected response %s", res.Status())
	}
	return res.JSON200, nil
}

// Me returns the app's own actor id.
func (s *SDK) Me(ctx context.Context) (uuid.UUID, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.me != uuid.Nil {
		return s.me, nil
	}
	res, err := s.Client.GetMeWithResponse(ctx)
	if err == nil {
		err = meadowboard.CheckResponse(res.HTTPResponse, res.Body)
	}
	if err != nil {
		return uuid.Nil, err
	}
	if res.JSON200 == nil {
		return uuid.Nil, fmt.Errorf("get me: unexpected response %s", res.Status())
	}
	s.me = res.JSON200.Actor.Id
	return s.me, nil
}

// Proposals implements API.
func (s *SDK) Proposals(ctx context.Context, itemID uuid.UUID) ([]gen.Proposal, error) {
	me, err := s.Me(ctx)
	if err != nil {
		return nil, err
	}
	var out []gen.Proposal
	for p, err := range meadowboard.All(ctx, func(ctx context.Context, cursor *string) ([]gen.Proposal, nullable.Nullable[string], error) {
		limit := 100
		res, err := s.Client.ListProposalsWithResponse(ctx, &gen.ListProposalsParams{Item: &itemID, Proposer: &me, Cursor: cursor, Limit: &limit})
		if err == nil {
			err = meadowboard.CheckResponse(res.HTTPResponse, res.Body)
		}
		if err != nil {
			return nil, nil, err
		}
		if res.JSON200 == nil {
			return nil, nil, fmt.Errorf("list proposals: unexpected response %s", res.Status())
		}
		return res.JSON200.Proposals, res.JSON200.NextCursor, nil
	}) {
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

// Propose implements API.
func (s *SDK) Propose(ctx context.Context, p mutations.Proposal) error {
	_, err := s.Submit.Propose(ctx, p)
	return err
}

// Link implements API.
func (s *SDK) Link(ctx context.Context, from, to uuid.UUID) (gen.MutationResultStatus, error) {
	res, err := s.Submit.LinkItems(ctx, gen.LinkItemsArgs{FromItemId: from, ToItemId: to, Kind: gen.LinkItemsArgsKindDuplicates})
	if err != nil {
		return "", err
	}
	return res.Status, nil
}

// Request implements API.
func (s *SDK) Request(ctx context.Context, id uuid.UUID) (*gen.RequestDetail, error) {
	res, err := s.Client.GetRequestWithResponse(ctx, id)
	if err == nil {
		err = meadowboard.CheckResponse(res.HTTPResponse, res.Body)
	}
	if err != nil {
		return nil, err
	}
	if res.JSON200 == nil {
		return nil, fmt.Errorf("get request: unexpected response %s", res.Status())
	}
	return res.JSON200, nil
}

// SimilarToText implements API.
func (s *SDK) SimilarToText(ctx context.Context, project uuid.UUID, text string, minScore float32, limit int) ([]gen.SimilarItem, error) {
	res, err := s.Client.FindSimilarItemsWithResponse(ctx, gen.FindSimilarItemsJSONRequestBody{
		Text:     &text,
		Project:  &project,
		MinScore: &minScore,
		Limit:    &limit,
	})
	if err == nil {
		err = meadowboard.CheckResponse(res.HTTPResponse, res.Body)
	}
	if IsUnavailable(err) {
		return nil, fmt.Errorf("%w: %w", ErrSimilarityUnavailable, err)
	}
	if err != nil {
		return nil, err
	}
	if res.JSON200 == nil {
		return nil, fmt.Errorf("find similar items: unexpected response %s", res.Status())
	}
	return res.JSON200.Results, nil
}

// LinkRequest implements API.
func (s *SDK) LinkRequest(ctx context.Context, requestID, itemID uuid.UUID) (gen.MutationResultStatus, error) {
	res, err := s.Submit.LinkRequestItem(ctx, gen.LinkRequestItemArgs{RequestId: requestID, ItemId: itemID})
	if err != nil {
		return "", err
	}
	return res.Status, nil
}
