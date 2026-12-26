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

var statusAttrs = map[string]string{
	"core":       ansiBold + ansiMagenta,
	"active":     ansiGreen,
	"candidate":  ansiYellow,
	"dormant":    ansiDim + ansiYellow,
	"conflicted": ansiRed,
	"retired":    ansiDim,
	"merged":     ansiDim,
}

// layout places the regions: the list on the left (or on top) and the
// detail area, which holds a rule's detail or the open form.
type layout struct {
	side                 bool
	listWidth, areaWidth int
	rules                bool
	listRows, areaRows   int // areaRows is 0 beside the list and when the stacked detail is dropped
}

func newLayout(width int) layout {
	if width < sideBySideWidth {
		return layout{listWidth: width, areaWidth: max(1, width-1)}
	}
	listWidth := (width - 1) / 2
	return layout{side: true, listWidth: listWidth, areaWidth: width - listWidth - 2}
}

// allocate shares rest rows between the list, the rule lines and the
// stacked detail. Short of rows it drops the detail first, then the rule
// lines; an area that needs rows (an open form, the menu, the resolve view)
// keeps them before both, leaving the list at least keep rows when it can.
func (l layout) allocate(rest, listLength, areaLength, need, keep int) layout {
	l.listRows = min(1, rest)
	rest -= l.listRows
	claimArea := func(rows int) {
		if !l.side && l.areaRows == 0 && rows > 0 && rest > rows {
			l.areaRows, rest = rows, rest-rows-1
		}
	}
	if need > 0 {
		if !l.side && rest < 2 {
			l.areaRows, l.listRows = rest+l.listRows, 0
			return l
		}
		claimArea(min(need, areaMinRows, rest-1))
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
	if l.listRows > 0 {
		body = append(body, dim(labelledRule(width, "")))
	}
	area := m.areaLines(l.areaWidth, l.areaRows)
	for i := range l.areaRows {
		body = append(body, margined(lineAt(area, i)))
	}
	return body
}

type headerTab struct{ key, name string }

// headerTabs is each tab's name and the key that opens it, by tab.
var headerTabs = [tabCount]headerTab{tabToday: {"0", "Today"}, tabSuggestions: {"1", "Suggestions"}, tabRules: {"2", "Rules"}, tabPacks: {"3", "Packs"}, tabPerformance: {"4", "Performance"}}

func (m Model) tabsLine(hasTitle, hasCounts bool) line {
	counts := map[tab]string{}
	if hasCounts {
		counts = map[tab]string{tabSuggestions: strconv.Itoa(len(m.inventory.Suggestions)), tabRules: strconv.Itoa(m.liveRuleCount()), tabPacks: strconv.Itoa(len(m.inventory.Packs)), tabPerformance: strconv.Itoa(len(m.inventory.Performance))}
	}
	tabs := line{}
	if hasTitle {
		tabs = line{{text: " Hunkyard "}}
	}
	for i, t := range headerTabs {
		label := span{text: " " + strings.TrimSpace(t.name+" "+counts[tab(i)]) + " "}
		if tab(i) == m.tab {
			label.attr = ansiBold + ansiReverse
		}
		if m.form.kind == "" {
			label.click = click{kind: clickKey, key: t.key}
		}
		tabs = append(tabs, span{text: " "}, label)
	}
	return tabs
}

// header is the tabs and, right-aligned, the suggestions' breakdown or the
// Rules filters; a breakdown that does not fit is left out whole. Short of
// room for the tabs and the filters that are set, the title goes first, then
// the counts.
func (m Model) header(width int) line {
	tabs, summary := line{}, line{}
	for _, form := range []struct{ hasTitle, hasCounts bool }{{true, true}, {false, true}, {false, false}} {
		tabs = m.tabsLine(form.hasTitle, form.hasCounts)
		summary = m.headerSummary(width - lineWidth(tabs) - 4)
		if lineWidth(tabs) <= width && setFilters(summary) == setFilters(m.headerSummary(width)) {
			break
		}
	}
	gap := width - lineWidth(tabs) - lineWidth(summary) - 1
	if lineWidth(summary) == 0 || gap < 3 {
		return tabs
	}
	return slices.Concat(tabs, line{{text: strings.Repeat(" ", gap)}}, summary, line{{text: " "}})
}

func (m Model) headerSummary(room int) line {
	switch m.tab {
	case tabSuggestions:
		return line{{text: m.suggestionSummary(), attr: ansiDim}}
	case tabRules:
		return m.filterSummary(room)
	case tabPerformance:
		return dim("last 7 days")
	}
	return nil
}

// setFilters counts the filters of a summary that are off their default.
func setFilters(summary line) int {
	set := 0
	for _, part := range summary {
		if part.attr == ansiBold {
			set++
		}
	}
	return set
}

// filterSummary is the Rules filters in room cells, as `3 of 9 · status
// live · scope all · surface all · "text"`: the count only when they narrow
// the list, the pack and layer only when set, the search only when there is
// one. A filter off its default is bold, the rest dim, and a click on a
// filter presses its key. Short of room it drops whole parts: the count,
// then the filters at their default, then surface, layer, pack, status,
// scope and the search.
func (m Model) filterSummary(room int) line {
	visible, total := len(m.visibleRules()), m.filterableRuleCount()
	parts := []span{
		{text: fmt.Sprintf("%d of %d", visible, total), attr: ansiDim},
		m.filterSpan("status "+statusFilters[m.statusFilter].name, m.statusFilter != 0, "t"),
		m.filterSpan("scope "+cmp.Or(repoShortName(m.scopeFilter), "all"), m.scopeFilter != "", "o"),
		m.filterSpan("surface "+cmp.Or(m.surfaceFilter, "all"), m.surfaceFilter != "", "f"),
		m.filterSpan(fmt.Sprintf("%q", m.search), true, "/"),
		m.filterSpan("pack "+m.packName(m.packFilter), true, "b"),
		m.filterSpan("layer "+layerName(m.layerFilter), true, "L"),
		m.filterSpan("compliance "+complianceFilters[m.compliance].name, true, "C"),
		m.filterSpan("sort useful", true, "U"),
	}
	if visible == total {
		parts[0].text = ""
	}
	if m.search == "" {
		parts[4].text = ""
	}
	if m.packFilter == "" {
		parts[5].text = ""
	}
	if m.layerFilter == "" {
		parts[6].text = ""
	}
	if m.compliance == 0 {
		parts[7].text = ""
	}
	if !m.byUseful {
		parts[8].text = ""
	}
	joined := func() line {
		summary := line{}
		for _, part := range parts {
			if part.text == "" {
				continue
			}
			if len(summary) > 0 {
				summary = append(summary, span{text: " · ", attr: ansiDim})
			}
			summary = append(summary, part)
		}
		return summary
	}
	dropOrder := []int{0, 3, 8, 6, 5, 7, 1, 2, 4}
	atDefault := func(i int) bool { return parts[i].attr == ansiDim }
	dropOrder = slices.Concat(
		slices.DeleteFunc(slices.Clone(dropOrder), func(i int) bool { return !atDefault(i) }),
		slices.DeleteFunc(slices.Clone(dropOrder), atDefault),
	)
	for _, drop := range dropOrder {
		if lineWidth(joined()) <= room {
			break
		}
		parts[drop].text = ""
	}
	return joined()
}

func (m Model) filterSpan(text string, set bool, key string) span {
	s := span{text: text, attr: ansiDim}
	if set {
		s.attr = ansiBold
	}
	if m.form.kind == "" {
		s.click = click{kind: clickKey, key: key}
	}
	return s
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
		if isLive(rule) || statusFilters[m.statusFilter].matches(m, rule) {
			count++
		}
	}
	return count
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
	if m.packFilter != "" {
		active = append(active, "pack "+m.packName(m.packFilter))
	}
	if m.layerFilter != "" {
		active = append(active, "layer "+layerName(m.layerFilter))
	}
	if m.compliance != 0 {
		active = append(active, "compliance "+complianceFilters[m.compliance].name)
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

// listEntry is one row of the list without the cursor column: an item, or a
// group header, which the cursor, the page keys, the wheel and clicks pass
// over.
type listEntry struct {
	ln         line
	index      int // the item's index into the suggestions or visibleRules(); -1 on a group header
	compliance compliance
}

// listEntries is every list row, the cursor's row, and what an empty list
// says in width cells. Each scope's rules start with a header naming it and
// counting them, also when the scope filter shows one scope.
func (m Model) listEntries(width int) (entries []listEntry, cursor int, empty []line) {
	switch m.tab {
	case tabToday:
		return m.todayEntries(width)
	case tabPerformance:
		return m.performanceEntries(width)
	case tabSuggestions:
		for i, suggestion := range m.inventory.Suggestions {
			entries = append(entries, listEntry{ln: m.suggestionRow(suggestion), index: i})
		}
		return entries, m.suggestionCursor, []line{plain(" No suggestions."), dim(" 2 browses the rules.")}
	case tabPacks:
		if len(m.inventory.Packs) > 0 {
			heading, rows := packTable(m.inventory.Packs)
			entries = append(entries, listEntry{ln: heading, index: -1})
			for i, row := range rows {
				entries = append(entries, listEntry{ln: row, index: i})
			}
		}
		return entries, m.packCursor + 1, []line{plain(" No packs installed."), dim(" Install one with: hunkyard preferences pack install SOURCE")}
	}
	visible := m.visibleRules()
	for i, rule := range visible {
		if i == 0 || scopeOf(rule) != scopeOf(visible[i-1]) {
			entries = append(entries, listEntry{ln: groupHeader(visible[i:], width), index: -1})
		}
		if i == m.ruleCursor {
			cursor = len(entries)
		}
		status := statusTag(rule)
		directive := span{text: collapsed(rule.Directive)}
		if !isLive(rule) {
			directive.attr = ansiDim
		}
		entries = append(entries, listEntry{ln: line{
			{text: status, attr: statusAttrs[status]},
			{text: strings.Repeat(" ", max(1, statusWidth+1-textWidth(status)))},
			usefulBar(usefulCount(rule.Graded)),
			{text: " "},
			directive,
		}, index: i, compliance: gradedCompliance(rule.Graded)})
	}
	if len(m.inventory.Rules) == 0 {
		return entries, cursor, []line{dim(" No rules yet")}
	}
	filters := m.activeFilters()
	if len(filters) == 0 {
		filters = []string{"status " + statusFilters[m.statusFilter].name}
	}
	return entries, cursor, filteredOut(filters, width)
}

// groupHeader is "── milo · 87 ───" across width cells, for the run of
// rules of one scope that rules starts with.
func groupHeader(rules []preferences.InventoryRule, width int) line {
	count := 0
	for count < len(rules) && scopeOf(rules[count]) == scopeOf(rules[0]) {
		count++
	}
	return headingLine(scopeName(scopeOf(rules[0]))+" · "+strconv.Itoa(count), width)
}

// filteredOut says which filters hide every rule and how to change them, on
// one line when it fits and else broken after the filters.
func filteredOut(filters []string, width int) []line {
	what := " No rules match " + strings.Join(filters, ", ") + ";"
	how := " t, o, f, b, L or / change the filters."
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

// listArea draws rows rows of the list in width cells: an item's row is the
// cursor column, the marker column, then the item, and the selected row is
// reversed across the whole column. When the window would start on a
// group's first rule it starts on the group's header instead, if the cursor
// stays in view. Without a form open a click on a row selects it, and one on
// its marker column marks or unmarks it.
func (m Model) listArea(entries []listEntry, cursor int, empty []line, width, rows int) []line {
	switch {
	case m.showHelp:
		return helpLines(width, m.inventory.GenerationID, m.adviserLabel, m.polishAdviserLabel, m.maintenanceLabel, m.autoPolishLabel, m.autoPolishTip)
	case len(entries) == 0:
		return empty
	}
	lines := []line{}
	start := windowStart(cursor, len(entries), rows)
	if start > 0 && entries[start-1].index < 0 && cursor < start-1+rows {
		start--
	}
	ids := m.rowIDs()
	for i := start; i < min(len(entries), start+rows); i++ {
		entry := entries[i]
		if entry.index < 0 {
			row := pad(entry.ln, width)
			if m.form.kind == "" {
				row = clickable(row, click{kind: clickHeader})
			}
			lines = append(lines, row)
			continue
		}
		lines = append(lines, m.listRow(entry, i == cursor, m.isMarked(ids[entry.index]), width))
	}
	return lines
}

// listRow is an item's row, tinted when its rule needs a look.
func (m Model) listRow(entry listEntry, isSelected, isMarked bool, width int) line {
	cursorCell, marker := span{text: "  "}, span{text: "  "}
	if isSelected {
		cursorCell.text = "❯ "
	}
	if isMarked {
		marker.text = markGlyph + " "
	}
	target, markTarget := click{kind: clickRow, index: entry.index}, click{kind: clickMark, index: entry.index}
	switch {
	case m.form.kind != "":
		target, markTarget = click{}, click{}
	case m.tab == tabPacks || m.tab == tabToday:
		markTarget = target
	}
	row := pad(slices.Concat(clickable(line{cursorCell}, target), clickable(line{marker}, markTarget), clickable(entry.ln, target)), width)
	row[len(row)-1].click = target
	switch tint := m.tints.of(entry.compliance); {
	case isSelected:
		return styled(row, ansiReverse)
	case tint != "":
		return styled(row, tint)
	}
	return row
}

// markGlyph stands in the marker column of a marked row.
const markGlyph = "*"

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

// detailLines is the selected row's detail.
func (m Model) detailLines(width int) []line {
	switch m.tab {
	case tabToday:
		return m.todayDetail(width)
	case tabPerformance:
		return m.performanceDetail(width)
	case tabRules:
		if rule, ok := m.selectedRule(); ok {
			return ruleDetail(rule, width)
		}
		return nil
	case tabPacks:
		if pack, ok := m.selectedPack(); ok {
			return packDetail(pack, width)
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
		status = append(status, cmp.Or(rule.PackTitle, "imported"))
	}
	if rule.IsMuted {
		status = append(status, "muted")
	}
	fields := []field{{"scope", scope, ""}, {"load", cmp.Or(strings.Join(load, ", "), "none"), ""}, {"seen", seen, ""}, {"sent", sentSummary(rule), ""}, {"status", strings.Join(status, ", "), statusAttrs[statusTag(rule)]}}
	if len(rule.GuardIDs) > 0 {
		fields = append(fields, field{"guards", strconv.Itoa(len(rule.GuardIDs)), ""})
	}
	fields = append(fields, gradingFields(rule.Graded)...)
	if len(rule.ConflictsWith) > 0 {
		fields = append(fields, field{"conflicts", strconv.Itoa(len(rule.ConflictsWith)), ""})
	}
	if rule.Layer != "" {
		fields = append(fields, field{"layer", layerName(rule.Layer), ""})
	}
	if reason := rule.NotDelivered; reason != "" {
		fields = append(fields, field{"not sent", cmp.Or(notDeliveredText[reason], reason), ansiYellow})
	}
	lines := append(plainLines(wrap(rule.Directive, width)), exampleLines(rule.Example, width)...)
	lines = append(lines, nil)
	// What the developer said is evidence for the rule, not its example.
	for _, example := range rule.Examples[:min(len(rule.Examples), maxExamples)] {
		fields = append(fields, field{"said", example, ""})
	}
	for _, f := range fields {
		for _, ln := range labelled(f.label, f.value, width) {
			ln[1].attr = f.attr
			lines = append(lines, ln)
		}
	}
	return lines
}

// sentSummary is how many sessions received the rule lately and about what
// that cost, or "" when none did.
func sentSummary(rule preferences.InventoryRule) string {
	if rule.SentSessions == 0 {
		return ""
	}
	return plural(rule.SentSessions, "session") + " in 7 days · about " + plural(rule.SentTokens, "token")
}

func plural(count int, noun string) string {
	if count == 1 {
		return "1 " + noun
	}
	return strconv.Itoa(count) + " " + noun + "s"
}

func labelled(label, value string, width int) []line {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	lines := []line{}
	indent := labelWidth
	head := span{text: padRight(label, indent), attr: ansiDim}
	if width <= indent+2 {
		lines = append(lines, line{{text: label, attr: ansiDim}, {}})
		head, indent = span{}, 0
	}
	continuation := span{text: strings.Repeat(" ", indent)}
	for _, part := range wrap(value, width-indent) {
		lines = append(lines, line{head, {text: part}})
		head = continuation
	}
	return lines
}
