package yardtui

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"github.com/BSH2409/hunkyard/internal/preferences"
	"github.com/BSH2409/hunkyard/internal/termui"
)

const (
	kindWidth  = 10
	scopeWidth = 12
)

var kindLabels = map[string]string{"conflict": "CONFLICT", "duplicate": "DUPLICATE", "observation": "PENDING", "stale_candidate": "STALE"}

var kindAttrs = map[string]string{"conflict": termui.AttrRed, "duplicate": termui.AttrYellow, "observation": termui.AttrCyan, "stale_candidate": termui.AttrDim}

var summaryGroups = []struct {
	kind, noun string
	counted    bool
}{
	{"conflict", "conflict", true},
	{"duplicate", "duplicate", true},
	{"observation", "pending", false},
	{"stale_candidate", "stale", false},
}

func (m Model) suggestionSummary() string {
	parts := []string{}
	for _, group := range summaryGroups {
		count := m.suggestionCount(group.kind)
		switch {
		case count == 0:
		case group.counted:
			parts = append(parts, termui.Plural(count, group.noun))
		default:
			parts = append(parts, strconv.Itoa(count)+" "+group.noun)
		}
	}
	return strings.Join(parts, " · ")
}

func (m Model) suggestionCount(kind string) int {
	count := 0
	for _, suggestion := range m.inventory.Suggestions {
		if suggestion.Kind == kind {
			count++
		}
	}
	return count
}

func (m Model) suggestionRow(suggestion preferences.Suggestion) termui.Line {
	kind := cmp.Or(kindLabels[suggestion.Kind], strings.ToUpper(suggestion.Kind))
	if suggestion.Kind == "stale_candidate" {
		kind += " " + strconv.Itoa(suggestion.AgeDays) + "d"
	}
	scopes, subject := m.suggestionScopesAndSubject(suggestion)
	return termui.Line{
		{Text: kind, Attr: kindAttrs[suggestion.Kind]},
		{Text: strings.Repeat(" ", max(1, kindWidth+1-termui.TextWidth(kind))) + termui.PadRight(scopeCell(scopes), scopeWidth) + " " + subject},
	}
}

func (m Model) suggestionScopesAndSubject(suggestion preferences.Suggestion) ([]string, string) {
	if suggestion.Kind == "observation" {
		observation := m.observation(suggestion.ObservationID)
		scope := "global"
		if observation.RepoKey != "" {
			scope = repoShortName(observation.RepoKey)
		}
		return []string{scope}, `"` + termui.Collapsed(observation.Excerpt) + `"`
	}
	scopes, subject := []string{}, ""
	for _, id := range suggestion.RuleIDs {
		rule, ok := m.rule(id)
		if !ok {
			subject = cmp.Or(subject, id)
			continue
		}
		subject = cmp.Or(subject, termui.Collapsed(rule.Directive))
		if name := scopeName(scopeOf(rule)); !slices.Contains(scopes, name) {
			scopes = append(scopes, name)
		}
	}
	return scopes, subject
}

func scopeCell(scopes []string) string {
	if len(scopes) <= 1 {
		return termui.Truncate(strings.Join(scopes, ""), scopeWidth)
	}
	more := " +" + strconv.Itoa(len(scopes)-1)
	return termui.Truncate(scopes[0], scopeWidth-termui.TextWidth(more)) + more
}

func (m Model) observation(id string) preferences.InventoryObservation {
	index := slices.IndexFunc(m.inventory.Observations, func(o preferences.InventoryObservation) bool { return o.ID == id })
	if index < 0 {
		return preferences.InventoryObservation{}
	}
	return m.inventory.Observations[index]
}

func (m Model) suggestionDetail(suggestion preferences.Suggestion, width int) []termui.Line {
	lines := termui.PlainLines(termui.Wrap(suggestion.Reason, width))
	if len(lines) > 0 {
		lines = append(lines, nil)
	}
	if suggestion.Kind == "observation" {
		observation := m.observation(suggestion.ObservationID)
		return append(lines, termui.PlainLines(termui.Wrap(`"`+observation.Excerpt+`"`, width))...)
	}
	lines = append(lines, m.memberBlocks(suggestion, width)...)
	if suggestion.Kind == "duplicate" {
		if proposal := duplicateProposal(suggestion); proposal != "" {
			lines = append(lines, nil, termui.Dim("suggested: "+proposal))
		}
	}
	return lines
}

func (m Model) directivesOf(suggestion preferences.Suggestion) []string {
	directives := []string{}
	for _, id := range suggestion.RuleIDs {
		directive := id
		if rule, ok := m.rule(id); ok {
			directive = termui.Collapsed(rule.Directive)
		}
		directives = append(directives, directive)
	}
	return directives
}

func (m Model) memberBlocks(suggestion preferences.Suggestion, width int) []termui.Line {
	directives := m.directivesOf(suggestion)
	lines := []termui.Line{}
	for i, id := range suggestion.RuleIDs {
		var bold map[string]bool
		if len(directives) == 2 {
			bold = distinctWords(directives[i], directives[1-i])
		}
		marker := "  "
		if suggestion.Kind == "conflict" && i == m.member || suggestion.Kind == "duplicate" && id == suggestion.RetainID {
			marker = "▸ "
		}
		if i > 0 {
			lines = append(lines, nil)
		}
		block := m.memberBlock(id, directives[i], marker, bold, width)
		for _, ln := range block {
			if suggestion.Kind == "conflict" {
				ln = termui.Clickable(termui.Pad(ln, width), termui.Click{Kind: clickMember, Index: i})
			}
			lines = append(lines, ln)
		}
	}
	return lines
}

func (m Model) memberBlock(id, directive, marker string, bold map[string]bool, width int) []termui.Line {
	lines := []termui.Line{}
	for i, wrapped := range boldWords(directive, max(1, width-2), bold) {
		head := termui.Span{Text: "  "}
		if i == 0 {
			head.Text = marker
		}
		lines = append(lines, append(termui.Line{head}, wrapped...))
	}
	if rule, ok := m.rule(id); ok {
		lines = append(lines, termui.Dim("  "+memberMeta(rule)))
	}
	return lines
}

func memberMeta(rule preferences.InventoryRule) string {
	parts := []string{scopeName(scopeOf(rule)), statusTag(rule)}
	if rule.Observations > 0 {
		parts = append(parts, "seen "+strconv.Itoa(rule.Observations)+"× in "+termui.Plural(rule.Sessions, "session"))
	}
	if rule.Explicit > 0 {
		parts = append(parts, strconv.Itoa(rule.Explicit)+" explicit")
	}
	return strings.Join(parts, " · ")
}

func duplicateProposal(suggestion preferences.Suggestion) string {
	parts := []string{}
	if suggestion.RetainID != "" {
		parts = append(parts, "keep the ▸ rule")
	}
	if suggestion.ScopeKind != "" {
		parts = append(parts, "scope "+scopeName(scope{suggestion.ScopeKind, suggestion.RepoKey}))
	}
	return strings.Join(parts, ", ")
}
