package yardtui

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/BSH2409/hunkyard/internal/termui"
)

type batchSpec struct {
	fits    func(Model, string) bool
	narrow  func(Model, []string) []string
	minimum int
	begin   func(Model, []string) (Model, *Effect)
}

type batchItem struct {
	id     string
	effect Effect
}

type batchPhase int

const (
	batchOff batchPhase = iota
	batchRunning
	batchFinishing
)

type batchRun struct {
	phase       batchPhase
	doing, done string
	items       []batchItem
	current     string
	total       int
	skipped     int
	applied     int
	refused     int
	refusal     string
	handled     []string
	stopping    bool
}

const stoppingMessage = "Stopping after this item…"

func (m Model) batching() bool { return m.batch.phase != batchOff }

func (m Model) batchRunning() bool { return m.batch.phase == batchRunning }

func (m Model) batchActions() []action {
	contexts := []string{onRule}
	if m.tab == tabSuggestions {
		contexts = append(slices.Collect(maps.Keys(kindLabels)), onSuggestion)
	}
	return slices.DeleteFunc(actionsIn(contexts), func(a action) bool { return a.batch == nil })
}

func (m Model) fitting(a action) []string {
	fitting := slices.DeleteFunc(m.markedInOrder(), func(id string) bool { return !a.batch.fits(m, id) })
	if a.batch.narrow != nil {
		return a.batch.narrow(m, fitting)
	}
	return fitting
}

func (m Model) offered(a action) bool {
	return len(m.fitting(a)) >= max(1, a.batch.minimum)
}

func (m Model) startBatch(a action) (Model, *Effect) {
	fitting := m.fitting(a)
	if len(fitting) == 0 {
		_, menu := a.labelsFor(m)
		m.message = fmt.Sprintf("%s fits none of the %d marked.", menu, len(m.marks()))
		return m, nil
	}
	return a.batch.begin(m, fitting)
}

func (m Model) runBatch(doing, done string, items []batchItem) (Model, *Effect) {
	m.form, m.showMenu, m.menuCursor = form{}, false, 0
	m.batch = batchRun{phase: batchRunning, doing: doing, done: done, items: items, total: len(items), skipped: len(m.marks()) - len(items)}
	return m.batchStep()
}

func (m Model) batchStep() (Model, *Effect) {
	b := &m.batch
	if b.phase != batchRunning {
		return m, nil
	}
	if b.stopping || len(b.items) == 0 {
		b.phase = batchFinishing
		return m, &Effect{Kind: effectReload}
	}
	item := b.items[0]
	b.items, b.current = b.items[1:], item.id
	m.message = fmt.Sprintf(b.doing, b.total-len(b.items), b.total)
	return m, &item.effect
}

func (m Model) batchItemDone(err error) Model {
	b := &m.batch
	if err != nil {
		b.refused++
		b.refusal = cmp.Or(b.refusal, err.Error())
		return m
	}
	b.applied++
	b.handled = append(slices.Clone(b.handled), b.current)
	return m
}

func (m Model) batchFinished() Model {
	b := m.batch
	for t := range m.selections {
		m.selections[t].marked = slices.DeleteFunc(slices.Clone(m.selections[t].marked), func(id string) bool { return slices.Contains(b.handled, id) })
	}
	sentence := fmt.Sprintf(b.done, b.applied)
	if b.skipped > 0 {
		sentence += ", skipped " + strconv.Itoa(b.skipped)
	}
	if b.refused > 0 {
		sentence += "; " + strconv.Itoa(b.refused) + " refused: " + strings.TrimRight(b.refusal, ".")
	}
	sentence += "."
	if b.stopping && len(b.items) > 0 {
		sentence = "Stopped. " + sentence
	}
	m.batch, m.message = batchRun{}, sentence
	return m
}

func (m Model) updateBatch(key termui.Key) (Model, *Effect) {
	if termui.KeyName(key) == "esc" && m.batch.phase == batchRunning {
		m.batch.stopping, m.message = true, stoppingMessage
	}
	return m, nil
}

func singleOnly(a action) string {
	label := []rune(cmp.Or(a.menu, a.hint))
	label[0] = unicode.ToUpper(label[0])
	return string(label) + " works on one item at a time; esc clears the marks."
}

func fitsRule(key string) func(Model, string) bool {
	return func(m Model, id string) bool {
		rule, ok := m.markedRule(id)
		return ok && ruleKeyRefusal(rule, key) == ""
	}
}

func fitsKind(kind string) func(Model, string) bool {
	return func(m Model, key string) bool {
		suggestion, ok := m.markedSuggestion(key)
		return ok && (kind == onSuggestion || suggestion.Kind == kind)
	}
}

func pinned(m Model, ids []string) []string {
	unpinned := slices.DeleteFunc(slices.Clone(ids), func(id string) bool {
		rule, _ := m.markedRule(id)
		return rule.IsPinned
	})
	if len(unpinned) > 0 {
		return unpinned
	}
	return ids
}

func (m Model) unpinsMarked() bool {
	return !slices.ContainsFunc(m.marks(), func(id string) bool {
		rule, ok := m.markedRule(id)
		return ok && ruleKeyRefusal(rule, "p") == "" && !rule.IsPinned
	})
}

func ruleBatch(kind EffectKind, doing, done string) func(Model, []string) (Model, *Effect) {
	return func(m Model, ids []string) (Model, *Effect) {
		items := []batchItem{}
		for _, id := range ids {
			if rule, ok := m.markedRule(id); ok {
				items = append(items, batchItem{id, Effect{Kind: kind, RuleID: rule.ID}})
			}
		}
		return m.runBatch(doing, done, items)
	}
}

func pinBatch(m Model, ids []string) (Model, *Effect) {
	if rule, _ := m.markedRule(ids[0]); rule.IsPinned {
		return ruleBatch(effectUnpin, "Unpinning %d of %d…", "Unpinned %d")(m, ids)
	}
	return ruleBatch(effectPin, "Pinning %d of %d…", "Pinned %d")(m, ids)
}

func confirmRetireBatch(m Model, ids []string) (Model, *Effect) {
	m.form = form{kind: formRetire, step: stepConfirm, choice: termui.AnswerNo, batch: ids}
	return m, nil
}

func chooseBatchScope(m Model, ids []string) (Model, *Effect) {
	scopes := m.scopeChoices()
	selected, _ := m.selectedRule()
	m.form = form{kind: formRescope, step: stepScope, scopes: scopes, choice: scopeIndex(scopes, scopeOf(selected)), batch: ids}
	return m, nil
}

func (m Model) rescopeBatch(ids []string, chosen scope) (Model, *Effect) {
	items := []batchItem{}
	for _, id := range ids {
		if rule, ok := m.markedRule(id); ok && scopeOf(rule) != chosen {
			items = append(items, batchItem{id, Effect{Kind: effectRescope, RuleID: rule.ID, ScopeKind: chosen.kind, RepoKey: chosen.repoKey}})
		}
	}
	if len(items) == 0 {
		m.form, m.message = form{}, "Every marked rule is "+scopeName(chosen)+" already."
		return m, nil
	}
	return m.runBatch("Rescoping %d of %d…", "Rescoped %d", items)
}

func ignoreBatch(m Model, keys []string) (Model, *Effect) {
	items := []batchItem{}
	for _, key := range keys {
		suggestion, _ := m.markedSuggestion(key)
		items = append(items, batchItem{key, Effect{Kind: effectIgnore, ObservationID: suggestion.ObservationID}})
	}
	return m.runBatch("Ignoring %d of %d…", "Ignored %d", items)
}

func separateBatch(m Model, keys []string) (Model, *Effect) {
	items := []batchItem{}
	for _, key := range keys {
		suggestion, _ := m.markedSuggestion(key)
		items = append(items, batchItem{key, Effect{Kind: effectSeparate, RuleIDs: slices.Clone(suggestion.RuleIDs)}})
	}
	return m.runBatch("Keeping %d of %d separate…", "Kept %d separate", items)
}

func resolveMarked(m Model, keys []string) (Model, *Effect) {
	if m.adviserProblem != "" {
		m.message = m.adviserProblem
		return m, nil
	}
	m.resolve = resolveRun{all: true, queue: slices.Clone(keys), total: len(keys)}
	return m.nextItem()
}

func mergeMarked(m Model, ids []string) (Model, *Effect) {
	if marked := len(m.marks()); len(ids) == 1 && marked > 1 {
		m.message = fmt.Sprintf(mergeFitsOneMarked, marked)
		return m, nil
	}
	return m.startMarkedMerge(ids), nil
}
