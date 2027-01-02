package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/meadowboard/app-triage/internal/triage"
	"github.com/meadowboard/app-triage/internal/ui"
	"github.com/meadowboard/sdk-go/meadowboard"
	"github.com/meadowboard/sdk-go/meadowboard/gen"
)

// uiCall is what the server posts to a declarative slot's endpoint
// (specs/app-manifest.md, Declarative UI).
type uiCall struct {
	Action  *string `json:"action"`
	Context struct {
		Slot      string     `json:"slot"`
		ItemID    *uuid.UUID `json:"item_id"`
		RequestID *uuid.UUID `json:"request_id"`
		ProjectID *uuid.UUID `json:"project_id"`
		ActorID   uuid.UUID  `json:"actor_id"`
		Locale    string     `json:"locale"`
	} `json:"context"`
}

// uiTimeout keeps the app's answer within the server's 10-second limit.
const uiTimeout = 9 * time.Second

func (s *Server) readUICall(w http.ResponseWriter, r *http.Request, slot string) (*uiCall, bool) {
	_, body, ok := s.readSigned(w, r)
	if !ok {
		return nil, false
	}
	var call uiCall
	if err := json.Unmarshal(body, &call); err != nil || call.Context.Slot != slot {
		http.Error(w, "", http.StatusBadRequest)
		return nil, false
	}
	call.Context.Locale = s.Catalog.Locale(call.Context.Locale)
	return &call, true
}

// handleSettings renders the settings page.
func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	call, ok := s.readUICall(w, r, "settings_page")
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, ui.SettingsPage(s.Catalog, call.Context.Locale,
		s.Triager.Settings, s.Triager.Locale, s.Manifest.Version))
}

// handlePanel renders the item side panel, after carrying out the action
// of the button the person pressed, if any.
//
// The panel lists only items of the same project that are neither
// confidential nor embargoed, and nothing at all for a restricted item.
// The server shows the panel only to a person who can see the item, and
// anyone who can see an unrestricted item can see its project and every
// unrestricted item in it (specs/permissions.md), so the panel never
// shows an item the person couldn't open.
func (s *Server) handlePanel(w http.ResponseWriter, r *http.Request) {
	call, ok := s.readUICall(w, r, "item_side_panel")
	if !ok {
		return
	}
	if call.Context.ItemID == nil {
		http.Error(w, "", http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), uiTimeout)
	defer cancel()
	locale, itemID := call.Context.Locale, *call.Context.ItemID
	api := s.Triager.API

	detail, err := api.Item(ctx, itemID)
	if err != nil {
		var p *meadowboard.Problem
		if errors.As(err, &p) && p.ReasonKey == "item.not_found" {
			writeJSON(w, http.StatusOK, ui.Message(s.Catalog, locale, "panel.title", "panel.not_found"))
			return
		}
		s.Log.Error("panel: get item", "item_id", itemID, "error", err)
		http.Error(w, "", http.StatusBadGateway)
		return
	}
	if triage.Restricted(detail.Item, s.Triager.Now()) {
		writeJSON(w, http.StatusOK, ui.ItemPanel(s.Catalog, ui.Panel{Locale: locale, Restricted: true}))
		return
	}

	var notice *ui.Notice
	if call.Action != nil {
		notice = s.panelAction(ctx, detail, *call.Action)
		if detail, err = api.Item(ctx, itemID); err != nil {
			s.Log.Error("panel: get item", "item_id", itemID, "error", err)
			http.Error(w, "", http.StatusBadGateway)
			return
		}
	}

	panel := ui.Panel{
		Locale:            locale,
		Links:             detail.Links,
		DuplicateMinScore: s.Triager.Settings.DuplicateMinScore,
		Notice:            notice,
	}
	panel.Suggestions, err = s.Triager.Analyze(ctx, detail.Item)
	switch {
	case triage.IsUnavailable(err):
		panel.Unavailable = true
	case err != nil:
		s.Log.Error("panel: analyze", "item_id", itemID, "error", err)
		http.Error(w, "", http.StatusBadGateway)
		return
	default:
		if panel.Proposals, err = api.Proposals(ctx, itemID); err != nil {
			s.Log.Error("panel: list proposals", "item_id", itemID, "error", err)
			http.Error(w, "", http.StatusBadGateway)
			return
		}
	}
	writeJSON(w, http.StatusOK, ui.ItemPanel(s.Catalog, panel))
}

// panelAction carries out a button press and says how it went.
func (s *Server) panelAction(ctx context.Context, detail *gen.ItemDetail, action string) *ui.Notice {
	item := detail.Item
	failed := &ui.Notice{Key: "panel.notice.failed", Tone: "warning"}
	if action == ui.ActionRetriage {
		out, err := s.Triager.Triage(ctx, item.Id)
		if triage.IsUnavailable(err) {
			return nil // the panel says why
		}
		if err != nil {
			s.Log.Error("panel: triage", "item_id", item.Id, "error", err)
			return failed
		}
		return &ui.Notice{Key: "panel.notice.proposed", Args: map[string]any{"count": out.Proposed}}
	}

	other, ok := ui.ParseDuplicateAction(action)
	if !ok {
		return nil // an action this version doesn't know: just render
	}
	// The action comes from the person's client. Act only on an item the
	// panel offers: one of the similar items, scoring high enough. That
	// also keeps the person from linking an item they can't see.
	sug, err := s.Triager.Analyze(ctx, item)
	if err != nil {
		if !triage.IsUnavailable(err) {
			s.Log.Error("panel: analyze", "item_id", item.Id, "error", err)
		}
		return failed
	}
	var target *triage.Candidate
	for i, c := range sug.Similar {
		if c.Item.Id == other && c.Score >= s.Triager.Settings.DuplicateMinScore {
			target = &sug.Similar[i]
		}
	}
	if target == nil {
		return &ui.Notice{Key: "panel.notice.not_candidate", Tone: "warning"}
	}
	args := map[string]any{"number": target.Item.Number}
	status, err := s.Triager.API.Link(ctx, item.Id, target.Item.Id)
	switch {
	case err != nil:
		s.Log.Error("panel: link", "item_id", item.Id, "error", err)
		return failed
	case status == gen.MutationResultStatusApplied:
		return &ui.Notice{Key: "panel.notice.linked", Args: args, Tone: "success"}
	case status == gen.MutationResultStatusProposed:
		return &ui.Notice{Key: "panel.notice.link_proposed", Args: args}
	}
	return failed
}

// handleRequestPanel renders the request side panel: the items of the
// request's project that look like what it is about, after linking the
// one the person asked for, if any.
//
// The server shows the panel only to a person who can see the request,
// which needs seeing its project, and never for a security report. The
// panel lists only unrestricted items of that project, which anyone who
// can see the project can open (specs/permissions.md). It never shows
// what the contact wrote.
func (s *Server) handleRequestPanel(w http.ResponseWriter, r *http.Request) {
	call, ok := s.readUICall(w, r, "request_side_panel")
	if !ok {
		return
	}
	if call.Context.RequestID == nil {
		http.Error(w, "", http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), uiTimeout)
	defer cancel()
	locale, requestID := call.Context.Locale, *call.Context.RequestID
	api := s.Triager.API

	detail, err := api.Request(ctx, requestID)
	if err != nil {
		var p *meadowboard.Problem
		if errors.As(err, &p) && p.ReasonKey == "request.not_found" {
			writeJSON(w, http.StatusOK, ui.Message(s.Catalog, locale, "panel.title", "request_panel.not_found"))
			return
		}
		s.Log.Error("request panel: get request", "request_id", requestID, "error", err)
		http.Error(w, "", http.StatusBadGateway)
		return
	}
	panel := ui.RequestPanel{Locale: locale}
	panel.Candidates, err = s.Triager.AnalyzeRequest(ctx, detail)
	switch {
	case triage.IsUnavailable(err):
		panel.Unavailable = true
		writeJSON(w, http.StatusOK, ui.RequestSidePanel(s.Catalog, panel))
		return
	case err != nil:
		s.Log.Error("request panel: analyze", "request_id", requestID, "error", err)
		http.Error(w, "", http.StatusBadGateway)
		return
	}
	if call.Action != nil {
		if panel.Notice = s.requestPanelAction(ctx, detail, panel.Candidates, *call.Action); panel.Notice != nil {
			if detail, err = api.Request(ctx, requestID); err != nil {
				s.Log.Error("request panel: get request", "request_id", requestID, "error", err)
				http.Error(w, "", http.StatusBadGateway)
				return
			}
		}
	}
	panel.Linked = detail.Request.ItemIds
	writeJSON(w, http.StatusOK, ui.RequestSidePanel(s.Catalog, panel))
}

// requestPanelAction links the request to the item the person asked for.
// The action comes from the person's client, so only an item the panel
// offers may be linked.
func (s *Server) requestPanelAction(ctx context.Context, detail *gen.RequestDetail, candidates []triage.Candidate, action string) *ui.Notice {
	other, ok := ui.ParseLinkAction(action)
	if !ok {
		return nil // an action this version doesn't know: just render
	}
	var target *triage.Candidate
	for i, c := range candidates {
		if c.Item.Id == other {
			target = &candidates[i]
		}
	}
	if target == nil {
		return &ui.Notice{Key: "panel.notice.not_candidate", Tone: "warning"}
	}
	status, err := s.Triager.API.LinkRequest(ctx, detail.Request.Id, target.Item.Id)
	switch {
	case err != nil:
		s.Log.Error("request panel: link", "request_id", detail.Request.Id, "error", err)
	case status == gen.MutationResultStatusApplied:
		return &ui.Notice{Key: "request_panel.notice.linked", Args: map[string]any{"number": target.Item.Number}, Tone: "success"}
	}
	return &ui.Notice{Key: "panel.notice.failed", Tone: "warning"}
}
