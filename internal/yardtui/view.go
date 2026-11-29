package yardtui

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/BSH2409/hunkyard/internal/preferences"
)

const (
	sideBySideWidth = 100
	areaMinRows     = 3
	labelWidth      = 10
	statusWidth     = 10
	maxExamples     = 2
	// Stacked under the list, the actions menu leaves the list this many
	// rows and scrolls; the resolve view leaves the cursor row and one row
	// on each side, so its title and decision fit a short screen.
	menuListRows    = 5
	resolveListRows = 3
)

type field struct{ label, value, attr string }

var statusAttrs = map[string]string{"core": ansiBold, "candidate": ansiYellow, "dormant": ansiYellow, "conflicted": ansiRed, "retired": ansiDim, "merged": ansiDim}

// layout places the regions: the list on the left (or on top) and the
// detail area, which holds a rule's detail or the open form.
type layout struct {
	side                 bool
	listWidth, areaWidth int
	filters, rules       bool
	listRows, areaRows   int // areaRows is 0 beside the list and when the stacked detail is dropped
}

func newLayout(width int) layout {
	if width < sideBySideWidth {
		return layout{listWidth: width, areaWidth: max(1, width-1)}
	}
	listWidth := (width - 1) / 2
	return layout{side: true, listWidth: listWidth, areaWidth: width - listWidth - 2}
}

// allocate shares rest rows between the list, the optional lines and the
// stacked detail. Short of rows it drops the detail first, then the rule
// lines; an area that needs rows (an open form, the menu, the resolve view)
// keeps them before both, leaving the list at least keep rows when it can.
func (l layout) allocate(rest, listLength, areaLength, need, keep int, filters bool) layout {
	l.listRows = min(1, rest)
	rest -= l.listRows
	claimArea := func(rows int) {
		if !l.side && l.areaRows == 0 && rows > 0 && rest > rows {
			l.areaRows, rest = rows, rest-rows-1
		}
	}
	if need > 0 {
		claimArea(min(need, areaMinRows, rest-1))
	}
	if filters && rest > 0 {
		l.filters, rest = true, rest-1
	}
	if rest >= 2 {
		l.rules, rest = true, rest-2
	}
	claimArea(min(areaLength, areaMinRows))
	if l.areaRows == 0 {
		l.listRows += rest
		return l
	}
	total := l.listRows + l.areaRows + rest
	want := max(min(areaLength, total/2), need)
	l.areaRows = max(1, min(total-keep, max(l.areaRows, total-listLength, want)))
	l.listRows = total - l.areaRows
	return l
}

func (m Model) body(l layout, width int, list []line) []line {
	body := []line{}
	if l.side {
		area := m.areaLines(l.areaWidth, l.listRows)
		for i := range l.listRows {
			body = append(body, slices.Concat(pad(lineAt(list, i), l.listWidth), dim("│"), margined(lineAt(area, i))))
		}
		return body
	}
	body = append(body, list[:min(len(list), l.listRows)]...)
	for len(body) < l.listRows {
		body = append(body, nil)
	}
	if l.areaRows == 0 {
		return body
	}
	body = append(body, dim(labelledRule(width, "")))
	area := m.areaLines(l.areaWidth, l.areaRows)
	for i := range l.areaRows {
		body = append(body, margined(lineAt(area, i)))
	}
	return body
}

// header is the tabs and, right-aligned, the inbox breakdown or how many
// rules the filters show; a summary that does not fit is left out whole.
func (m Model) header(width int) line {
	inbox, rules := tabLabel("Inbox", len(m.inventory.Suggestions), m.tab == tabInbox), tabLabel("Rules", m.liveRuleCount(), m.tab == tabRules)
	if m.form.kind == "" {
		inbox.click, rules.click = click{kind: clickKey, key: "1"}, click{kind: clickKey, key: "2"}
	}
	header := line{{text: " Preference Yard  "}, inbox, {text: " "}, rules}
	summary := m.inboxSummary()
	if m.tab == tabRules {
		summary = ""
		if len(m.activeFilters()) > 0 {
			summary = fmt.Sprintf("%d of %d shown", len(m.visibleRules()), m.filterableRuleCount())
		}
	}
	gap := width - lineWidth(header) - textWidth(summary) - 1
	if summary == "" || gap < 3 {
		return header
	}
	return append(header, span{text: strings.Repeat(" ", gap)}, span{text: summary, attr: ansiDim}, span{text: " "})
}

func (m Model) liveRuleCount() int {
	count := 0
	for _, rule := range m.inventory.Rules {
		if isLive(rule) {
			count++
		}
	}
	return count
}

// filterableRuleCount is the live rules the Rules tab counts, plus the
// retired ones the status filter admits.
func (m Model) filterableRuleCount() int {
	count := 0
	for _, rule := range m.inventory.Rules {
		if isLive(rule) || statusFilters[m.statusFilter].matches(rule) {
			count++
		}
	}
	return count
}

func tabLabel(name string, count int, active bool) span {
	label := span{text: " " + name + " " + strconv.Itoa(count) + " "}
	if active {
		label.attr = ansiBold + ansiReverse
	}
	return label
}

func (m Model) filterLine() line {
	text := fmt.Sprintf(" status: %s  scope: %s  surface: %s", statusFilters[m.statusFilter].name, cmp.Or(repoShortName(m.scopeFilter), "all"), cmp.Or(m.surfaceFilter, "all"))
	if m.search != "" {
		text += fmt.Sprintf("  search: %q", m.search)
	}
	return dim(text)
}

// activeFilters names each filter not at its default, as "scope milo".
func (m Model) activeFilters() []string {
	active := []string{}
	if m.statusFilter != 0 {
		active = append(active, "status "+statusFilters[m.statusFilter].name)
	}
	if m.scopeFilter != "" {
		active = append(active, "scope "+repoShortName(m.scopeFilter))
	}
	if m.surfaceFilter != "" {
		active = append(active, "surface "+m.surfaceFilter)
	}
	if m.search != "" {
		active = append(active, fmt.Sprintf("search %q", m.search))
	}
	return active
}

func (l layout) ruleLine(width int, joint, label string) line {
	if !l.side {
		return dim(labelledRule(width, label))
	}
	return dim(labelledRule(l.listWidth, label) + joint + strings.Repeat("─", width-l.listWidth-1))
}

func labelledRule(width int, label string) string {
	if label == "" || textWidth(label)+3 > width {
		return strings.Repeat("─", width)
	}
	return strings.Repeat("─", width-textWidth(label)-3) + " " + label + " ─"
}

// listEntries is every list row without the cursor column, the cursor, and
// what an empty list says in width cells.
func (m Model) listEntries(width int) (entries []line, cursor int, empty []line) {
	if m.tab == tabInbox {
		for _, suggestion := range m.inventory.Suggestions {
			entries = append(entries, m.inboxRow(suggestion))
		}
		return entries, m.inboxCursor, []line{plain(" Inbox clear."), dim(" 2 browses the rules.")}
	}
	visible := m.visibleRules()
	for _, rule := range visible {
		mark := " "
		if m.isMarked(rule.ID) {
			mark = "*"
		}
		status := statusTag(rule)
		scope := padRight(truncate(scopeName(scopeOf(rule)), scopeWidth), scopeWidth)
		entries = append(entries, line{
			{text: mark + " "},
			{text: status, attr: statusAttrs[status]},
			{text: strings.Repeat(" ", max(1, statusWidth+1-textWidth(status))) + scope + " " + collapsed(rule.Directive)},
		})
	}
	if len(m.inventory.Rules) == 0 {
		return entries, m.ruleCursor, []line{dim(" No rules yet")}
	}
	filters := m.activeFilters()
	if len(filters) == 0 {
		filters = []string{"status " + statusFilters[m.statusFilter].name}
	}
	return entries, m.ruleCursor, filteredOut(filters, width)
}

// filteredOut says which filters hide every rule and how to change them, on
// one line when it fits and else broken after the filters.
func filteredOut(filters []string, width int) []line {
	what := " No rules match " + strings.Join(filters, ", ") + ";"
	how := " t, o, f or / change the filters."
	if textWidth(what+how) <= width {
		return []line{{{text: what}, {text: how, attr: ansiDim}}}
	}
	lines := []line{}
	for _, text := range wrap(what, max(1, width-1)) {
		lines = append(lines, plain(" "+text))
	}
	for _, text := range wrap(how, max(1, width-1)) {
		lines = append(lines, dim(" "+text))
	}
	return lines
}

func statusTag(rule preferences.InventoryRule) string {
	switch {
	case rule.Status != "superseded":
		return rule.Status
	case rule.SupersededBy != "":
		return "merged"
	}
	return "retired"
}

func scopeName(s scope) string {
	if s.kind == "global" {
		return "global"
	}
	return repoShortName(s.repoKey)
}

// repoShortName drops the "-<12 hex>" digest RepositoryKey appends.
func repoShortName(repoKey string) string {
	name, digest := repoKey, ""
	if i := strings.LastIndex(repoKey, "-"); i >= 0 {
		name, digest = repoKey[:i], repoKey[i+1:]
	}
	if len(digest) != 12 || strings.Trim(digest, "0123456789abcdef") != "" {
		return repoKey
	}
	return name
}

// listArea draws rows rows of the list in width cells; the selected row is
// reversed across the whole column. Without a form open a click on a row
// selects it.
func (m Model) listArea(entries []line, cursor int, empty []line, width, rows int) []line {
	switch {
	case m.showHelp:
		return helpLines(width, m.inventory.GenerationID)
	case len(entries) == 0:
		return empty
	}
	lines := []line{}
	start := windowStart(cursor, len(entries), rows)
	for i := start; i < min(len(entries), start+rows); i++ {
		row := pad(append(line{{text: "  "}}, entries[i]...), width)
		if i == cursor {
			row = styled(pad(append(line{{text: "❯ "}}, entries[i]...), width), ansiReverse)
		}
		if m.form.kind == "" {
			row = clickable(row, click{kind: clickRow, index: i})
		}
		lines = append(lines, row)
	}
	return lines
}

// windowStart is the first row shown of count rows when rows fit on screen:
// the cursor sits in the middle unless an end of the list is in view.
func windowStart(cursor, count, rows int) int {
	return max(0, min(cursor-rows/2, count-rows))
}

func (m Model) areaLines(width, rows int) []line {
	switch {
	case m.form.kind != "":
		return m.formLines(width, rows)
	case m.resolve.showing():
		return m.resolveLines(width, rows)
	case m.showMenu:
		return m.menuArea(width, rows)
	}
	return m.detailLines(width)
}

// detailLines is the selected rule's or inbox item's detail.
func (m Model) detailLines(width int) []line {
	if m.tab == tabRules {
		if rule, ok := m.selectedRule(); ok {
			return ruleDetail(rule, width)
		}
		return nil
	}
	if suggestion, ok := m.selectedSuggestion(); ok {
		return m.suggestionDetail(suggestion, width)
	}
	return nil
}

func ruleDetail(rule preferences.InventoryRule, width int) []line {
	scope := "global"
	if rule.ScopeKind == "repository" {
		scope = "repository · " + repoShortName(rule.RepoKey)
	}
	load := slices.Clone(rule.Surfaces)
	if rule.IsPinned {
		load = append(load, "always")
	}
	seen := plural(rule.Observations, "time") + " · " + plural(rule.Sessions, "session")
	if rule.Explicit > 0 {
		seen += " · " + strconv.Itoa(rule.Explicit) + " explicit"
	}
	status := []string{statusTag(rule)}
	if rule.IsAccepted {
		status = append(status, "accepted")
	}
	if !rule.IsEditable {
		status = append(status, "imported")
	}
	fields := []field{{"scope", scope, ""}, {"load", cmp.Or(strings.Join(load, ", "), "none"), ""}, {"seen", seen, ""}, {"status", strings.Join(status, ", "), statusAttrs[statusTag(rule)]}}
	if len(rule.GuardIDs) > 0 {
		fields = append(fields, field{"guards", strconv.Itoa(len(rule.GuardIDs)), ""})
	}
	if len(rule.ConflictsWith) > 0 {
		fields = append(fields, field{"conflicts", strconv.Itoa(len(rule.ConflictsWith)), ""})
	}
	for _, example := range rule.Examples[:min(len(rule.Examples), maxExamples)] {
		fields = append(fields, field{"example", example, ""})
	}
	lines := append(plainLines(wrap(rule.Directive, width)), nil)
	for _, f := range fields {
		for _, ln := range labelled(f.label, f.value, width) {
			ln[1].attr = f.attr
			lines = append(lines, ln)
		}
	}
	return lines
}

func plural(count int, noun string) string {
	if count == 1 {
		return "1 " + noun
	}
	return strconv.Itoa(count) + " " + noun + "s"
}

func labelled(label, value string, width int) []line {
	return hanging(span{text: padRight(label, labelWidth), attr: ansiDim}, value, width)
}

// hanging wraps text beside head, indenting the following lines under it.
func hanging(head span, text string, width int) []line {
	lines := []line{}
	indent := strings.Repeat(" ", textWidth(head.text))
	for i, part := range wrap(text, max(1, width-len(indent))) {
		if i == 0 {
			lines = append(lines, line{head, {text: part}})
			continue
		}
		lines = append(lines, line{{text: indent}, {text: part}})
	}
	return lines
}
