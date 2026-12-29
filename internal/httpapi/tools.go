package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/google/uuid"
	"github.com/meadowboard/app-triage/internal/triage"
	"github.com/meadowboard/sdk-go/apptools"
	"github.com/meadowboard/sdk-go/meadowboard"
	"github.com/meadowboard/sdk-go/meadowboard/gen"
)

// TriageItemResult is the structured result of the triage_item tool.
type TriageItemResult struct {
	Item      ToolItem          `json:"item"`
	Duplicate *ToolSimilarItem  `json:"likely_duplicate"`
	Similar   []ToolSimilarItem `json:"similar"`
	Labels    []ToolLabel       `json:"suggested_labels"`
	// Proposed counts the proposals this call made, with propose set.
	Proposed int `json:"proposed"`
}

// ToolItem names an item.
type ToolItem struct {
	ID     uuid.UUID `json:"id"`
	Number int       `json:"number"`
	Title  string    `json:"title"`
}

// ToolSimilarItem is a similar item and what the app did about it.
type ToolSimilarItem struct {
	ToolItem
	Score float32 `json:"score"`
	// LinkedAsDuplicate is true when the items are linked as duplicates.
	LinkedAsDuplicate bool `json:"linked_as_duplicate"`
	// ProposalStatus is the status of the app's newest proposal to link
	// them, or null.
	ProposalStatus *string `json:"proposal_status"`
}

// ToolLabel is a suggested label.
type ToolLabel struct {
	ID             uuid.UUID `json:"id"`
	Name           string    `json:"name"`
	Votes          int       `json:"votes"`
	Of             int       `json:"of"`
	ProposalStatus *string   `json:"proposal_status"`
}

// handleTools answers the calls of the app's MCP tools.
func (s *Server) handleTools(w http.ResponseWriter, r *http.Request) {
	if s.Verifier == nil {
		http.Error(w, "", http.StatusServiceUnavailable)
		return
	}
	h := apptools.Handler{
		Verifier:      s.Verifier,
		BaseURL:       s.APIURL,
		Options:       s.ClientOptions,
		Tools:         map[string]apptools.Tool{"triage_item": s.triageItem},
		FailedMessage: s.Catalog.Format("en", "tools.error.failed", nil) + " (triage.failed)",
		Logger:        s.Log,
	}
	h.ServeHTTP(w, r)
}

// triageItem answers the triage_item tool: what Triage suggests for an
// item, and, with propose set, proposes it.
//
// It uses only the call's own access, never the app's: the caller may name
// any item, and the server then answers only what the caller can see.
func (s *Server) triageItem(ctx context.Context, call *apptools.Call) (*apptools.Result, error) {
	var args struct {
		ItemID  uuid.UUID `json:"item_id"`
		Propose bool      `json:"propose"`
	}
	dec := json.NewDecoder(bytes.NewReader(call.Arguments))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&args); err != nil || args.ItemID == uuid.Nil {
		return nil, s.toolError("tools.error.args", "triage.args_invalid")
	}
	client, err := call.Client()
	if err != nil {
		return nil, err
	}
	caller := *s.Triager
	t := &caller
	t.API = s.callerAPI(client)

	detail, err := t.API.Item(ctx, args.ItemID)
	var p *meadowboard.Problem
	if errors.As(err, &p) && p.ReasonKey == "item.not_found" {
		return nil, s.toolError("tools.error.item_not_found", "item.not_found")
	}
	if err != nil {
		return nil, fmt.Errorf("get item: %w", err)
	}
	item := detail.Item
	// Triage ignores restricted items even for a caller who can see them:
	// its proposals would quote them.
	if triage.Restricted(item, t.Now()) {
		return nil, s.toolError("tools.error.item_not_found", "item.not_found")
	}

	var sug *triage.Suggestions
	proposed := 0
	if args.Propose {
		var out *triage.Outcome
		out, err = t.Triage(ctx, item.Id)
		if out != nil {
			sug, proposed = out.Suggestions, out.Proposed
		}
	} else {
		sug, err = t.Analyze(ctx, item)
	}
	if triage.IsUnavailable(err) {
		return nil, s.toolError("tools.error.unavailable", "search.embeddings_unavailable")
	}
	if err != nil {
		return nil, fmt.Errorf("triage: %w", err)
	}
	if args.Propose {
		// Links and proposals changed.
		if detail, err = t.API.Item(ctx, item.Id); err != nil {
			return nil, fmt.Errorf("get item: %w", err)
		}
	}
	proposals, err := t.API.Proposals(ctx, item.Id)
	if err != nil {
		return nil, fmt.Errorf("list proposals: %w", err)
	}

	out := TriageItemResult{
		Item:     ToolItem{ID: item.Id, Number: item.Number, Title: item.Title},
		Similar:  []ToolSimilarItem{},
		Labels:   []ToolLabel{},
		Proposed: proposed,
	}
	for _, c := range sug.Similar {
		si := ToolSimilarItem{
			ToolItem:          ToolItem{ID: c.Item.Id, Number: c.Item.Number, Title: c.Item.Title},
			Score:             c.Score,
			LinkedAsDuplicate: triage.Linked(detail.Links, item.Id, c.Item.Id),
			ProposalStatus:    status(triage.LinkProposals(proposals, item.Id, c.Item.Id)),
		}
		out.Similar = append(out.Similar, si)
		if sug.Duplicate != nil && sug.Duplicate.Item.Id == c.Item.Id {
			d := si
			out.Duplicate = &d
		}
	}
	for _, l := range sug.Labels {
		out.Labels = append(out.Labels, ToolLabel{
			ID: l.Label.Id, Name: l.Label.Name, Votes: l.Votes, Of: l.Of,
			ProposalStatus: status(triage.LabelProposals(proposals, item.Id, l.Label.Id)),
		})
	}
	text, err := json.Marshal(out)
	if err != nil {
		return nil, err
	}
	return &apptools.Result{Text: string(text), Structured: out}, nil
}

// status returns the status of the newest proposal, or nil.
func status(ps []gen.Proposal) *string {
	if len(ps) == 0 {
		return nil
	}
	s := string(ps[0].Status)
	return &s
}

// callerAPI is the Meadowboard API as the caller of a tool.
func (s *Server) callerAPI(client *meadowboard.Client) triage.API {
	if s.CallerAPI != nil {
		return s.CallerAPI(client)
	}
	return triage.NewSDK(client)
}

func (s *Server) toolError(key, reason string) error {
	return &apptools.Error{Message: s.Catalog.Format("en", key, nil), ReasonKey: reason}
}
