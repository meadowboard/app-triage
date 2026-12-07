// Package ui builds the app's declarative UI trees (AppUiNode in the
// specs). The host renders them with its own accessible components, so
// the trees carry only structure and localised text.
package ui

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/meadowboard/app-triage/internal/triage"
	"github.com/meadowboard/sdk-go/meadowboard/gen"
)

// Node is one node of a declarative UI tree.
type Node struct {
	Type     string `json:"type"`
	Title    string `json:"title,omitempty"`
	Label    string `json:"label,omitempty"`
	Value    string `json:"value,omitempty"`
	Text     string `json:"text,omitempty"`
	Action   string `json:"action,omitempty"`
	Tone     string `json:"tone,omitempty"`
	Children []Node `json:"children,omitempty"`
}

// Messages formats localised text.
type Messages interface {
	Format(locale, key string, args map[string]any) string
}

// Actions a person can take in the item panel.
const (
	ActionRetriage = "retriage"
	// actionDuplicatePrefix is followed by the id of the item to mark the
	// panel's item a duplicate of.
	actionDuplicatePrefix = "dup-"
)

// DuplicateAction returns the action that marks the panel's item a
// duplicate of other.
func DuplicateAction(other uuid.UUID) string { return actionDuplicatePrefix + other.String() }

// ParseDuplicateAction returns the item a duplicate action names.
func ParseDuplicateAction(action string) (uuid.UUID, bool) {
	rest, ok := strings.CutPrefix(action, actionDuplicatePrefix)
	if !ok {
		return uuid.Nil, false
	}
	id, err := uuid.Parse(rest)
	if err != nil || id.String() != rest {
		return uuid.Nil, false
	}
	return id, true
}

// Notice is a message about the action the person just took.
type Notice struct {
	Key  string
	Args map[string]any
	Tone string
}

// Panel is what the item side panel shows.
type Panel struct {
	Locale string
	// Restricted is true for a confidential or embargoed item: the panel
	// then shows nothing about it.
	Restricted bool
	// Unavailable is true when similarity search can't run.
	Unavailable bool
	Suggestions *triage.Suggestions
	Links       []gen.ItemLink
	Proposals   []gen.Proposal
	// DuplicateMinScore is the score from which a similar item may be
	// marked as a duplicate in the panel.
	DuplicateMinScore float32
	Notice            *Notice
}

// maxCandidates bounds the similar items the panel lists.
const maxCandidates = 5

// ItemPanel returns the tree of the item side panel.
func ItemPanel(m Messages, p Panel) Node {
	t := func(key string, args map[string]any) string { return m.Format(p.Locale, key, args) }
	root := Node{Type: "card", Title: t("panel.title", nil)}
	if p.Notice != nil {
		tone := p.Notice.Tone
		if tone == "" {
			tone = "info"
		}
		root.Children = append(root.Children, Node{Type: "badge", Label: t(p.Notice.Key, p.Notice.Args), Tone: tone})
	}
	switch {
	case p.Restricted:
		root.Children = append(root.Children, Node{Type: "text", Text: t("panel.restricted", nil)})
		return fit(root)
	case p.Unavailable || p.Suggestions == nil:
		root.Children = append(root.Children, Node{Type: "text", Text: t("panel.unavailable", nil)})
		return fit(root)
	}

	s := p.Suggestions
	if len(s.Similar) == 0 && len(s.Labels) == 0 {
		root.Children = append(root.Children, Node{Type: "text", Text: t("panel.nothing", nil)})
	}
	if n := min(len(s.Similar), maxCandidates); n > 0 {
		list := Node{Type: "list"}
		for _, c := range s.Similar[:n] {
			list.Children = append(list.Children, candidate(t, p, c))
		}
		root.Children = append(root.Children,
			Node{Type: "card", Title: t("panel.similar.title", map[string]any{"count": n}), Children: []Node{list}})
	}
	if len(s.Labels) > 0 {
		list := Node{Type: "list"}
		for _, l := range s.Labels {
			row := Node{Type: "card", Children: []Node{{
				Type:  "field",
				Label: t("panel.label", map[string]any{"label": l.Label.Name}),
				Value: t("panel.label.votes", map[string]any{"votes": l.Votes, "of": l.Of}),
			}}}
			if b, ok := proposalBadge(t, p.Proposals, func(pr gen.Proposal) bool {
				return pr.Mutation.Name == gen.ProposedMutationNameAddLabel && argEq(pr, "label_id", l.Label.Id)
			}); ok {
				row.Children = append(row.Children, b)
			}
			list.Children = append(list.Children, row)
		}
		root.Children = append(root.Children,
			Node{Type: "card", Title: t("panel.labels.title", nil), Children: []Node{list}})
	}
	root.Children = append(root.Children,
		Node{Type: "divider"},
		Node{Type: "button", Label: t("panel.action.retriage", nil), Action: ActionRetriage})
	return fit(root)
}

// maxTitleArg bounds an item title inside a message, so the message fits
// the node's limit in any language.
const maxTitleArg = 120

// Limits of AppUiNode properties, in characters.
const (
	maxTitle = 200
	maxLabel = 200
	maxValue = 2000
	maxText  = 4000
)

// fit shortens every text of a tree to the limits of AppUiNode, because
// the host drops a node that breaks them.
func fit(n Node) Node {
	n.Title = clip(n.Title, maxTitle)
	n.Label = clip(n.Label, maxLabel)
	n.Value = clip(n.Value, maxValue)
	n.Text = clip(n.Text, maxText)
	for i, c := range n.Children {
		n.Children[i] = fit(c)
	}
	return n
}

// clip shortens s to at most n characters, ending it with an ellipsis
// when it was cut.
func clip(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return strings.TrimRightFunc(string(r[:n-1]), unicode.IsSpace) + "…"
}

func candidate(t func(string, map[string]any) string, p Panel, c triage.Candidate) Node {
	self := p.Suggestions.Item.Id
	row := Node{
		Type:  "card",
		Title: t("panel.candidate.title", map[string]any{"number": c.Item.Number, "title": clip(c.Item.Title, maxTitleArg)}),
		Children: []Node{{
			Type: "text",
			Text: t("panel.candidate.score", map[string]any{"score": triage.Percent(p.Locale, c.Score)}),
		}},
	}
	if isLinked(p.Links, self, c.Item.Id) {
		return withChild(row, Node{Type: "badge", Label: t("panel.status.linked", nil), Tone: "success"})
	}
	b, proposed := proposalBadge(t, p.Proposals, func(pr gen.Proposal) bool {
		return pr.Mutation.Name == gen.ProposedMutationNameLinkItems &&
			(argEq(pr, "from_item_id", self) && argEq(pr, "to_item_id", c.Item.Id) ||
				argEq(pr, "from_item_id", c.Item.Id) && argEq(pr, "to_item_id", self))
	})
	if proposed {
		row = withChild(row, b)
	}
	if c.Score >= p.DuplicateMinScore {
		row = withChild(row, Node{
			Type:   "button",
			Label:  t("panel.action.duplicate", map[string]any{"number": c.Item.Number}),
			Action: DuplicateAction(c.Item.Id),
		})
	}
	return row
}

func withChild(n Node, c Node) Node {
	n.Children = append(n.Children, c)
	return n
}

// proposalBadge returns a badge for the newest matching proposal.
// Proposals come newest first.
func proposalBadge(t func(string, map[string]any) string, ps []gen.Proposal, match func(gen.Proposal) bool) (Node, bool) {
	for _, pr := range ps {
		if !match(pr) {
			continue
		}
		switch pr.Status {
		case gen.ProposalStatusOpen:
			return Node{Type: "badge", Label: t("panel.status.open", nil), Tone: "info"}, true
		case gen.ProposalStatusApproved:
			return Node{Type: "badge", Label: t("panel.status.approved", nil), Tone: "success"}, true
		case gen.ProposalStatusRejected:
			return Node{Type: "badge", Label: t("panel.status.rejected", nil), Tone: "neutral"}, true
		default:
			return Node{Type: "badge", Label: t("panel.status.not_applied", nil), Tone: "warning"}, true
		}
	}
	return Node{}, false
}

func argEq(p gen.Proposal, key string, id uuid.UUID) bool {
	s, _ := p.Mutation.Args[key].(string)
	got, err := uuid.Parse(s)
	return err == nil && got == id
}

func isLinked(links []gen.ItemLink, a, b uuid.UUID) bool {
	for _, l := range links {
		if l.Kind == gen.ItemLinkKindDuplicates &&
			(l.FromItemId == a && l.ToItemId == b || l.FromItemId == b && l.ToItemId == a) {
			return true
		}
	}
	return false
}

// SettingsPage returns the tree of the settings page. The settings are
// read-only here: they are set where the app runs.
func SettingsPage(m Messages, locale string, s triage.Settings, rationaleLocale, version string) Node {
	t := func(key string, args map[string]any) string { return m.Format(locale, key, args) }
	field := func(labelKey, valueKey string, args map[string]any) Node {
		return Node{Type: "field", Label: t(labelKey, nil), Value: t(valueKey, args)}
	}
	return fit(Node{Type: "card", Title: t("settings.title", nil), Children: []Node{
		{Type: "text", Text: t("settings.intro", nil)},
		{Type: "list", Children: []Node{
			field("settings.duplicate_min_score", "settings.similarity", map[string]any{"score": triage.Percent(locale, s.DuplicateMinScore)}),
			field("settings.label_min_score", "settings.similarity", map[string]any{"score": triage.Percent(locale, s.LabelMinScore)}),
			field("settings.label_neighbours", "settings.items", map[string]any{"count": s.LabelNeighbours}),
			field("settings.label_min_votes", "settings.items", map[string]any{"count": s.LabelMinVotes}),
			field("settings.locale", "settings.locale.value", map[string]any{"locale": rationaleLocale}),
			field("settings.version", "settings.version.value", map[string]any{"version": version}),
		}},
	}})
}

// Message returns a tree with a single message, for when there is
// nothing else to show.
func Message(m Messages, locale, titleKey, textKey string) Node {
	return fit(Node{Type: "card", Title: m.Format(locale, titleKey, nil), Children: []Node{
		{Type: "text", Text: m.Format(locale, textKey, nil)},
	}})
}
