package yardtui

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/BSH2409/hunkyard/internal/preferences"
)

const (
	sideBySideWidth = 100
	areaMinRows     = 3
	labelWidth      = 10
	statusWidth     = 10
	kindWidth       = 10
	maxScopeWidth   = 16
	maxExamples     = 2
	helpIndent      = 11
	hintGap         = "   "
)

type keyHint struct{ key, label string }

type field struct{ label, value string }

var kindLabels = map[string]string{"conflict": "CONFLICT", "duplicate": "DUPLICATE", "observation": "PENDING", "stale_candidate": "STALE"}

// inboxKeys mirrors the actions updateInbox accepts for each suggestion kind.
var inboxKeys = []struct{ kind, key, label string }{
	{"conflict", "c", "keep selected"},
	{"conflict", "tab", "next member"},
	{"duplicate", "m", "merge"},
	{"duplicate", "d", "keep separate"},
	{"observation", "n", "new rule"},
	{"observation", "i", "ignore"},
	{"stale_candidate", "a", "accept"},
	{"stale_candidate", "x", "retire"},
}

var ruleKeyLabels = map[string]string{"a": "accept", "g": "rescope", "e": "edit", "s": "surfaces", "p": "pin", "x": "retire", "u": "restore", " ": "mark", "m": "merge"}

var (
	filterHints  = []keyHint{{"t", "status"}, {"o", "scope"}, {"f", "surface"}, {"/", "search"}}
	globalHints  = []keyHint{{"1", "inbox"}, {"2", "rules"}, {"r", "reload"}, {"?", "help"}, {"q", "quit"}}
	chooserHints = []keyHint{{"↑↓", "move"}, {"enter", "choose"}, {"esc", "cancel"}}
	formHints    = map[formStep][]keyHint{
		stepText:     {{"enter", "confirm"}, {"esc", "cancel"}},
		stepSurfaces: {{"space", "toggle"}, {"enter", "confirm"}, {"esc", "cancel"}},
		stepConfirm:  {{"y", "yes"}, {"n", "no"}, {"esc", "cancel"}},
	}
)

var formTitles = map[formKind]string{
	formSearch: "Search rules", formEdit: "Edit directive", formSurfaces: "Surfaces", formRescope: "Rescope",
	formRetire: "Retire rule", formMerge: "Merge rules", formCreate: "New rule",
}

var stepPrompts = map[formStep]string{stepRetained: "keep which rule?", stepScope: "which scope?", stepSurfaces: "load on which surfaces?"}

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
// lines; an open form keeps its rows before both.
func (l layout) allocate(rest, listLength, areaLength int, formOpen, filters bool) layout {
	l.listRows = min(1, rest)
	rest -= l.listRows
	claimArea := func(rows int) {
		if !l.side && l.areaRows == 0 && rows > 0 && rest > rows {
			l.areaRows, rest = rows, rest-rows-1
		}
	}
	if formOpen {
		claimArea(min(areaLength, areaMinRows, rest-1))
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
	want := min(areaLength, total/2)
	if formOpen {
		want = areaLength
	}
	l.areaRows = min(total-1, max(l.areaRows, total-listLength, want))
	l.listRows = total - l.areaRows
	return l
}

// View draws the model as exactly height lines of at most width cells.
func (m Model) View(width, height int) []string {
	if height <= 0 {
		return []string{}
	}
	if width <= 0 {
		return make([]string, height)
	}
	entries, cursor, empty := m.listEntries(time.Now())
	l := newLayout(width)
	listLength := max(1, len(entries))
	if m.showHelp {
		listLength = len(helpLines(l.listWidth))
	}
	l = l.allocate(max(0, height-2), listLength, len(m.areaLines(l.areaWidth, height)), m.form.kind != "", m.tab == tabRules)
	position := ""
	if !m.showHelp && len(entries) > l.listRows {
		position = fmt.Sprintf("%d/%d", cursor+1, len(entries))
	}

	screen := []line{m.header(width)}
	if l.filters {
		screen = append(screen, m.filterLine())
	}
	if l.rules {
		screen = append(screen, l.ruleLine(width, "┬", position))
	}
	screen = append(screen, m.body(l, width, m.listArea(entries, cursor, empty, l.listWidth, l.listRows))...)
	if l.rules {
		screen = append(screen, l.ruleLine(width, "┴", ""))
	}
	if height > 1 {
		screen = append(screen, m.footer())
	}
	rendered := make([]string, len(screen))
	for i, ln := range screen {
		rendered[i] = render(clip(ln, width))
	}
	return rendered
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

func (m Model) header(width int) line {
	header := line{{text: " Preference Yard  "}, tabLabel("Inbox", len(m.inventory.Suggestions), m.tab == tabInbox), {text: " "}, tabLabel("Rules", len(m.inventory.Rules), m.tab == tabRules)}
	room := width - lineWidth(header) - 3
	generation := "generation " + m.inventory.GenerationID
	if textWidth(generation) > room {
		generation = truncate(m.inventory.GenerationID, room)
	}
	if m.inventory.GenerationID == "" || room < 4 {
		return header
	}
	gap := strings.Repeat(" ", width-lineWidth(header)-textWidth(generation)-1)
	return append(header, span{text: gap}, span{text: generation, attr: ansiDim})
}

func tabLabel(name string, count int, active bool) span {
	label := span{text: " " + name + " " + strconv.Itoa(count) + " "}
	if active {
		label.attr = ansiReverse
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

// listEntries is the text of every list row without the cursor column, the
// cursor, and what an empty list says.
func (m Model) listEntries(now time.Time) (entries []string, cursor int, empty string) {
	if m.tab == tabInbox {
		for _, suggestion := range m.inventory.Suggestions {
			entries = append(entries, padRight(cmp.Or(kindLabels[suggestion.Kind], strings.ToUpper(suggestion.Kind)), kindWidth)+" "+m.suggestionSummary(suggestion, now))
		}
		return entries, m.inboxCursor, "Nothing to review"
	}
	visible := m.visibleRules()
	scopeWidth := 0
	for _, rule := range visible {
		scopeWidth = max(scopeWidth, textWidth(scopeName(scopeOf(rule))))
	}
	scopeWidth = min(scopeWidth, maxScopeWidth)
	for _, rule := range visible {
		mark := " "
		if m.isMarked(rule.ID) {
			mark = "*"
		}
		scope := padRight(truncate(scopeName(scopeOf(rule)), scopeWidth), scopeWidth)
		entries = append(entries, mark+" "+padRight(statusTag(rule), statusWidth)+" "+scope+" "+rule.Directive)
	}
	if len(m.inventory.Rules) == 0 {
		return entries, m.ruleCursor, "No rules yet"
	}
	return entries, m.ruleCursor, "No rules match the filters"
}

func (m Model) suggestionSummary(suggestion preferences.Suggestion, now time.Time) string {
	switch suggestion.Kind {
	case "observation":
		observation := m.observation(suggestion.ObservationID)
		return `"` + observation.Excerpt + `"`
	case "stale_candidate":
		rule, ok := m.onlyRule(suggestion)
		if !ok {
			return ""
		}
		if updated, err := time.Parse(time.RFC3339Nano, rule.UpdatedAt); err == nil {
			return strconv.Itoa(int(now.Sub(updated)/(24*time.Hour))) + "d · " + scopeName(scopeOf(rule))
		}
		return scopeName(scopeOf(rule))
	}
	scopes := []string{}
	for _, id := range suggestion.RuleIDs {
		if rule, ok := m.rule(id); ok {
			scopes = append(scopes, scopeName(scopeOf(rule)))
		}
	}
	return strconv.Itoa(len(suggestion.RuleIDs)) + " rules · " + strings.Join(sortedUnique(scopes), ", ")
}

// observation is the pending observation id names, or the zero one.
func (m Model) observation(id string) preferences.InventoryObservation {
	index := slices.IndexFunc(m.inventory.Observations, func(o preferences.InventoryObservation) bool { return o.ID == id })
	if index < 0 {
		return preferences.InventoryObservation{}
	}
	return m.inventory.Observations[index]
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

func (m Model) listArea(entries []string, cursor int, empty string, width, rows int) []line {
	switch {
	case m.showHelp:
		return helpLines(width)
	case len(entries) == 0:
		return []line{dim(" " + empty)}
	}
	lines := []line{}
	start := windowStart(cursor, len(entries), rows)
	for i := start; i < min(len(entries), start+rows); i++ {
		if i == cursor {
			lines = append(lines, line{{text: padRight(truncate("❯"+entries[i], width), width), attr: ansiReverse}})
			continue
		}
		lines = append(lines, plain(" "+entries[i]))
	}
	return lines
}

// windowStart is the first row shown of count rows when rows fit on screen:
// the cursor sits in the middle unless an end of the list is in view.
func windowStart(cursor, count, rows int) int {
	return max(0, min(cursor-rows/2, count-rows))
}

// helpLines is the key table: one section per inbox kind, then the rule,
// filter and global keys, each section packed into as few lines as fit.
func helpLines(width int) []line {
	type section struct {
		heading string
		hints   []keyHint
	}
	sections := []section{}
	for _, k := range inboxKeys {
		if heading := kindLabels[k.kind]; len(sections) == 0 || sections[len(sections)-1].heading != heading {
			sections = append(sections, section{heading: heading})
		}
		last := &sections[len(sections)-1]
		last.hints = append(last.hints, keyHint{k.key, k.label})
	}
	ruleHints := []keyHint{}
	for _, key := range ruleKeys {
		ruleHints = append(ruleHints, keyHint{key, ruleKeyLabels[key]})
	}
	anywhere := append(slices.Clone(globalHints), keyHint{"esc", "leave a form"}, keyHint{"ctrl+c", "quit"})
	sections = append(sections, section{"Rules", ruleHints}, section{"Filters", filterHints}, section{"Anywhere", anywhere})
	lines := []line{}
	for _, s := range sections {
		for i, text := range packHints(s.hints, width-helpIndent) {
			head := span{text: strings.Repeat(" ", helpIndent)}
			if i == 0 {
				head = span{text: padRight(" "+s.heading, helpIndent), attr: ansiDim}
			}
			lines = append(lines, line{head, {text: text}})
		}
	}
	return lines
}

// packHints joins hints into lines of at most width cells without
// splitting a key from its label.
func packHints(hints []keyHint, width int) []string {
	lines := []string{}
	current := ""
	for _, hint := range hints {
		text := keyDisplay(hint.key) + " " + hint.label
		if current != "" && textWidth(current)+len(hintGap)+textWidth(text) > width {
			lines, current = append(lines, current), ""
		}
		if current != "" {
			current += hintGap
		}
		current += text
	}
	if current != "" {
		lines = append(lines, current)
	}
	return lines
}

func keyDisplay(key string) string {
	if key == " " {
		return "space"
	}
	return key
}

func (m Model) areaLines(width, rows int) []line {
	if m.form.kind != "" {
		return m.formLines(width, rows)
	}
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
	status := []string{rule.Status}
	if rule.IsAccepted {
		status = append(status, "accepted")
	}
	if !rule.IsEditable {
		status = append(status, "imported")
	}
	fields := []field{{"scope", scope}, {"load", cmp.Or(strings.Join(load, ", "), "none")}, {"seen", seen}, {"status", strings.Join(status, ", ")}}
	if len(rule.GuardIDs) > 0 {
		fields = append(fields, field{"guards", strconv.Itoa(len(rule.GuardIDs))})
	}
	if len(rule.ConflictsWith) > 0 {
		fields = append(fields, field{"conflicts", strconv.Itoa(len(rule.ConflictsWith))})
	}
	for _, example := range rule.Examples[:min(len(rule.Examples), maxExamples)] {
		fields = append(fields, field{"example", example})
	}
	lines := append(plainLines(wrap(rule.Directive, width)), nil)
	for _, f := range fields {
		lines = append(lines, labelled(f.label, f.value, width)...)
	}
	return lines
}

func plural(count int, noun string) string {
	if count == 1 {
		return "1 " + noun
	}
	return strconv.Itoa(count) + " " + noun + "s"
}

func (m Model) suggestionDetail(suggestion preferences.Suggestion, width int) []line {
	lines := plainLines(wrap(suggestion.Reason, width))
	if len(lines) > 0 {
		lines = append(lines, nil)
	}
	if suggestion.Kind == "observation" {
		observation := m.observation(suggestion.ObservationID)
		return append(lines, plainLines(wrap(`"`+observation.Excerpt+`"`, width))...)
	}
	for i, id := range suggestion.RuleIDs {
		marker := "  "
		if suggestion.Kind == "conflict" && i == m.member {
			marker = "▸ "
		}
		directive := id
		if rule, ok := m.rule(id); ok {
			directive = rule.Directive
		}
		lines = append(lines, hanging(span{text: marker}, directive, width)...)
	}
	return lines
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

// formLines draws the open form in rows rows; short of rows it drops the
// title before the widget.
func (m Model) formLines(width, rows int) []line {
	title := formTitles[m.form.kind]
	if prompt := stepPrompts[m.form.step]; prompt != "" {
		title += " · " + prompt
	}
	head := []line{plain(title), nil}
	if rows-len(head) < min(len(m.formBody(width, rows)), 2) {
		return m.formBody(width, rows)
	}
	return append(head, m.formBody(width, rows-len(head))...)
}

func (m Model) formBody(width, rows int) []line {
	switch m.form.step {
	case stepText:
		label := "directive"
		if m.form.kind == formSearch {
			label = "search"
		}
		return []line{editorLine(label, m.form.input, width)}
	case stepConfirm:
		body := append(m.confirmSummary(width), nil, plain("y / n"))
		if len(body) > rows {
			body = append(body[:max(0, rows-1)], plain("y / n"))
		}
		return body
	}
	return m.choiceLines(rows)
}

// editorLine shows the end of input and the cursor block; the label goes
// first when the line is too narrow for it.
func editorLine(label, input string, width int) line {
	editor := line{}
	if prefix := label + ": "; textWidth(prefix)+2 <= width {
		editor = append(editor, span{text: prefix, attr: ansiDim})
	}
	return append(editor, span{text: tail(input, width-lineWidth(editor)-1)}, span{text: "█"})
}

func (m Model) confirmSummary(width int) []line {
	f := m.form
	switch f.kind {
	case formRetire:
		directive := f.ruleID
		if rule, ok := m.rule(f.ruleID); ok {
			directive = rule.Directive
		}
		return append([]line{plain("Retire this rule?")}, plainLines(wrap(directive, width))...)
	case formMerge:
		lines := append([]line{plain("Merge " + strconv.Itoa(len(f.members)) + " rules into this one:")}, plainLines(wrap(f.directive, width))...)
		return append(lines, labelled("scope", scopeName(f.scope), width)...)
	}
	lines := append([]line{plain("Create this rule:")}, plainLines(wrap(f.directive, width))...)
	lines = append(lines, labelled("scope", scopeName(f.scope), width)...)
	return append(lines, labelled("load", strings.Join(f.checked, ", "), width)...)
}

func (m Model) choiceLines(rows int) []line {
	f := m.form
	texts := []string{}
	switch f.step {
	case stepRetained:
		for _, id := range f.members {
			rule, _ := m.rule(id)
			texts = append(texts, cmp.Or(rule.Directive, id))
		}
	case stepScope:
		for _, s := range f.scopes {
			texts = append(texts, scopeName(s))
		}
	default:
		for _, option := range f.options {
			box := "[ ] "
			if slices.Contains(f.checked, option) {
				box = "[x] "
			}
			texts = append(texts, box+option)
		}
	}
	lines := []line{}
	start := windowStart(f.choice, len(texts), rows)
	for i := start; i < min(len(texts), start+rows); i++ {
		if i == f.choice {
			lines = append(lines, line{{text: "▸ " + texts[i], attr: ansiReverse}})
			continue
		}
		lines = append(lines, plain("  "+texts[i]))
	}
	return lines
}

func (m Model) footer() line {
	if m.message != "" {
		return plain(" " + m.message)
	}
	return dim(" " + strings.Join(packHints(m.footerHints(), math.MaxInt), hintGap))
}

func (m Model) footerHints() []keyHint {
	switch {
	case m.showHelp:
		return []keyHint{{"any key", "closes help"}}
	case m.form.kind != "" && formHints[m.form.step] != nil:
		return formHints[m.form.step]
	case m.form.kind != "":
		return chooserHints
	}
	hints := m.itemHints()
	if m.tab == tabRules {
		hints = append(hints, filterHints...)
	}
	return append(hints, globalHints...)
}

// itemHints lists the keys the selected item accepts, asking the model's
// own refusal rules.
func (m Model) itemHints() []keyHint {
	hints := []keyHint{}
	if m.tab == tabRules {
		rule, ok := m.selectedRule()
		if !ok {
			return hints
		}
		for _, key := range ruleKeys {
			if ruleKeyRefusal(rule, key) != "" || key == "m" && len(m.marks) < 2 {
				continue
			}
			hints = append(hints, keyHint{key, ruleKeyLabel(rule, key, m.isMarked(rule.ID))})
		}
		return hints
	}
	suggestion, ok := m.selectedSuggestion()
	if !ok {
		return hints
	}
	for _, k := range inboxKeys {
		if k.kind != suggestion.Kind {
			continue
		}
		if rule, found := m.onlyRule(suggestion); k.kind == "stale_candidate" && (!found || ruleKeyRefusal(rule, k.key) != "") {
			continue
		}
		hints = append(hints, keyHint{k.key, k.label})
	}
	return hints
}

func ruleKeyLabel(rule preferences.InventoryRule, key string, marked bool) string {
	switch {
	case key == "p" && rule.IsPinned:
		return "unpin"
	case key == " " && marked:
		return "unmark"
	}
	return ruleKeyLabels[key]
}
