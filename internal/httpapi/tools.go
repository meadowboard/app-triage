package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/meadowboard/app-triage/internal/triage"
	"github.com/meadowboard/sdk-go/meadowboard"
	"github.com/meadowboard/sdk-go/meadowboard/gen"
)

// toolCall is what the server posts to a tool's endpoint
// (specs/app-manifest.md, MCP tool calls).
type toolCall struct {
	CallID     string          `json:"call_id"`
	Tool       string          `json:"tool"`
	Arguments  json.RawMessage `json:"arguments"`
	ActorID    string          `json:"actor_id"`
	OnBehalfOf string          `json:"on_behalf_of_actor_id"`
}

// toolResult is an MCP tool result (AppToolResult in the specs).
type toolResult struct {
	Content           []toolContent `json:"content"`
	StructuredContent any           `json:"structuredContent,omitempty"`
	IsError           bool          `json:"isError"`
}

type toolContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// toolTimeout keeps the answer within the server's 30-second limit.
const toolTimeout = 25 * time.Second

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

// handleTriageItem answers the triage_item tool: what Triage suggests for
// an item, and, with propose set, proposes it.
func (s *Server) handleTriageItem(w http.ResponseWriter, r *http.Request) {
	_, body, ok := s.readSigned(w, r)
	if !ok {
		return
	}
	var call toolCall
	if err := json.Unmarshal(body, &call); err != nil || call.Tool != "triage_item" {
		http.Error(w, "", http.StatusBadRequest)
		return
	}
	var args struct {
		ItemID  uuid.UUID `json:"item_id"`
		Propose bool      `json:"propose"`
	}
	dec := json.NewDecoder(bytes.NewReader(call.Arguments))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&args); err != nil || args.ItemID == uuid.Nil {
		writeJSON(w, http.StatusOK, s.toolError("tools.error.args", "triage.args_invalid"))
		return
	}
	// The person the agent acts for decides what may be shown.
	person, err := uuid.Parse(call.OnBehalfOf)
	if err != nil {
		person, err = uuid.Parse(call.ActorID)
	}
	if err != nil {
		http.Error(w, "", http.StatusBadRequest)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), toolTimeout)
	defer cancel()
	res, reason := s.triageItem(ctx, person, args.ItemID, args.Propose)
	writeJSON(w, http.StatusOK, res)
	if reason != "" {
		s.Log.Info("tool call refused", "call_id", call.CallID, "reason", reason)
	}
}

func (s *Server) triageItem(ctx context.Context, person, itemID uuid.UUID, propose bool) (toolResult, string) {
	t := s.Triager
	notFound := s.toolError("tools.error.item_not_found", "item.not_found")
	detail, err := t.API.Item(ctx, itemID)
	var p *meadowboard.Problem
	if errors.As(err, &p) && p.ReasonKey == "item.not_found" {
		return notFound, "item.not_found"
	}
	if err != nil {
		s.Log.Error("tool: get item", "item_id", itemID, "error", err)
		return s.toolError("tools.error.failed", "triage.failed"), "triage.failed"
	}
	item := detail.Item
	// An agent may name any item, so check that the person it acts for
	// may see it. Answer exactly as for a missing item otherwise.
	if triage.Restricted(item, t.Now()) {
		return notFound, "restricted"
	}
	visible, err := s.Access.CanSeeProject(ctx, person, item.ProjectId)
	if err != nil || !visible {
		if err != nil {
			s.Log.Error("tool: check access", "item_id", itemID, "error", err)
		}
		return notFound, "not visible"
	}

	var sug *triage.Suggestions
	proposed := 0
	if propose {
		var out *triage.Outcome
		out, err = t.Triage(ctx, itemID)
		if out != nil {
			sug, proposed = out.Suggestions, out.Proposed
		}
	} else {
		sug, err = t.Analyze(ctx, item)
	}
	if triage.IsUnavailable(err) {
		return s.toolError("tools.error.unavailable", "search.embeddings_unavailable"), "unavailable"
	}
	if err != nil {
		s.Log.Error("tool: triage", "item_id", itemID, "error", err)
		return s.toolError("tools.error.failed", "triage.failed"), "triage.failed"
	}
	if propose {
		// Links and proposals changed.
		if detail, err = t.API.Item(ctx, itemID); err != nil {
			return s.toolError("tools.error.failed", "triage.failed"), "triage.failed"
		}
	}
	proposals, err := t.API.Proposals(ctx, itemID)
	if err != nil {
		s.Log.Error("tool: list proposals", "item_id", itemID, "error", err)
		return s.toolError("tools.error.failed", "triage.failed"), "triage.failed"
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
	text, _ := json.Marshal(out)
	return toolResult{Content: []toolContent{{Type: "text", Text: string(text)}}, StructuredContent: out}, ""
}

// status returns the status of the newest proposal, or nil.
func status(ps []gen.Proposal) *string {
	if len(ps) == 0 {
		return nil
	}
	s := string(ps[0].Status)
	return &s
}

// toolError is an error result: a sentence followed by the reason key, as
// the server writes its own (specs/app-manifest.md).
func (s *Server) toolError(key, reason string) toolResult {
	return toolResult{
		Content: []toolContent{{Type: "text", Text: s.Catalog.Format("en", key, nil) + " (" + reason + ")"}},
		IsError: true,
	}
}

// AccessChecker says whether a person may see a project's unrestricted
// items. *access.Checker implements it.
type AccessChecker interface {
	CanSeeProject(ctx context.Context, person, projectID uuid.UUID) (bool, error)
}
