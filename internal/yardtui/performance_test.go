package yardtui

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/BSH2409/hunkyard/internal/preferences"
	"github.com/BSH2409/hunkyard/internal/termui"
)

// performanceInventory is packInventory with one row in each performance
// list, and a pack among those not sent.
func performanceInventory() preferences.Inventory {
	inventory := packInventory()
	for i := range inventory.Rules {
		switch r := &inventory.Rules[i]; r.ID {
		case "r-active":
			r.SaidAgain, r.SaidAgainSent, r.SentSessions, r.SentTokens = 2, 1, 41, 1240
		case "r-core":
			r.Graded = &preferences.RuleGrades{Useful: 3, Ignored: 3}
		case "r-imported":
			r.SentSessions, r.SentTokens = 740, 18500
			r.Graded = &preferences.RuleGrades{Useful: 1, NotUseful: 9}
		}
	}
	inventory.Performance = []preferences.PerformanceItem{
		{List: preferences.PerformanceSaidAgain, RuleID: "r-active"},
		{List: preferences.PerformanceIgnored, RuleID: "r-core"},
		{List: preferences.PerformanceRarelyUseful, RuleID: "r-imported"},
		{List: preferences.PerformanceNotSent, RuleID: "r-dup1"},
		{List: preferences.PerformanceNotSent, Pack: "shared-backend"},
	}
	return inventory
}

func TestPerformanceListsRowsUnderTheirReason(t *testing.T) {
	m, _ := press(NewModel(performanceInventory()), keys("4"))
	screen := screenOf(m, 80, 40)
	assertInOrder(t, screen, "Performance 5",
		"Said again · 1", "❯", "2 times", "Directive of r-active",
		"Ignored · 1", "3 edits", "Directive of r-core",
		"Rarely useful · 1", "18500 tokens", "Directive of r-imported",
		"Not sent · 2", "rule", "Directive of r-dup1", "pack", "🧱 Backend")
}

// detailText is the detail pane wide enough that no sentence wraps.
func detailText(m Model) string {
	lines := []string{}
	for _, ln := range m.detailLines(200) {
		lines = append(lines, stripANSI(termui.Render(ln, false)))
	}
	return strings.Join(lines, "\n")
}

func TestPerformanceDetailSaysWhyAndWhatToDo(t *testing.T) {
	for _, tc := range []struct {
		name, keys string
		want       []string
	}{
		{"said again", "4", []string{"You said this again 2 times in 7 days, 1 of them in a session it was sent to.", "Write a check for it (C), reword it (e), add an example (E) or pin it (p).", "41 sessions in 7 days · about 1240 tokens", "not graded"}},
		{"ignored and pinned", "4 j", []string{"3 graded edits broke it although the agent had it.", "Write a check for it (C), reword it (e) or add an example (E)."}},
		{"rarely useful pack rule", "4 j j", []string{"It cost about 18500 tokens in 7 days, and few graded edits needed it.", "Mute it (z) if you do not need it."}},
		{"unsent rule", "4 j j j", []string{"No session received it in 7 days, though others of its scope were sent.", "Retire it (x) if you do not need it."}},
		{"unsent pack", "4 end", []string{"No session received its rules in 7 days.", "Turn it off (d) if you do not need it.", "https://example.test/packs.git"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, _ := press(NewModel(performanceInventory()), keys(tc.keys))
			text := detailText(m)
			for _, want := range tc.want {
				if !strings.Contains(text, want) {
					t.Errorf("detail lacks %q:\n%s", want, text)
				}
			}
		})
	}
}

func TestPerformanceDetailOfAPackWithoutASourceSaysHowToRemoveIt(t *testing.T) {
	inventory := performanceInventory()
	for i := range inventory.Packs {
		inventory.Packs[i].Source = ""
	}
	m, _ := press(NewModel(inventory), keys("4 end"))
	detail := detailText(m)
	if !strings.Contains(detail, "hunkyard preferences pack remove shared-backend") || strings.Contains(detail, "Turn it off (d)") {
		t.Fatalf("detail:\n%s", detail)
	}
}

func TestPerformanceActionsWorkOnTheSelectedRow(t *testing.T) {
	for _, tc := range []struct {
		name, keys  string
		wantEffect  *Effect
		wantMessage string
	}{
		{name: "pin a rule", keys: "4 p", wantEffect: &Effect{Kind: effectPin, RuleID: "r-active"}},
		{name: "retire a rule", keys: "4 j j j x y", wantEffect: &Effect{Kind: effectRetire, RuleID: "r-dup1"}},
		{name: "mute a pack rule", keys: "4 j j z", wantEffect: &Effect{Kind: effectMute, Pack: "shared-backend", RuleID: "r-imported"}},
		{name: "a pack rule is read-only", keys: "4 j j e", wantMessage: readOnlyMessage},
		{name: "disable a pack", keys: "4 end d", wantEffect: &Effect{Kind: effectDisablePack, Pack: "shared-backend"}},
		{name: "disable a pack from the menu", keys: "4 end enter enter", wantEffect: &Effect{Kind: effectDisablePack, Pack: "shared-backend"}},
		{name: "a rule key on a pack", keys: "4 end x", wantMessage: "x does nothing here; press ? for help."},
		{name: "a pack key on a rule", keys: "4 d", wantMessage: "d does nothing here; press ? for help."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, effect := press(NewModel(performanceInventory()), keys(tc.keys))
			if !reflect.DeepEqual(effect, tc.wantEffect) || m.message != tc.wantMessage {
				t.Fatalf("effect %+v message %q, want %+v %q", effect, m.message, tc.wantEffect, tc.wantMessage)
			}
		})
	}
}

func TestPerformanceMarksRunInListOrderAndGoWithTheirRows(t *testing.T) {
	m, _ := press(NewModel(performanceInventory()), keys("4 j j j space home space"))
	if got := m.markedInOrder(); !slices.Equal(got, []string{"r-active", "r-dup1"}) {
		t.Fatalf("marked = %v", got)
	}
	running, effect := press(m, keys("p"))
	if effect == nil || effect.Kind != effectPin || effect.RuleID != "r-active" || !running.batching() {
		t.Fatalf("effect = %+v", effect)
	}
	fewer := performanceInventory()
	fewer.Performance = fewer.Performance[1:]
	if m, _ = m.Loaded(fewer, "", nil); !slices.Equal(m.marks(), []string{"r-dup1"}) {
		t.Fatalf("marks after reload = %v", m.marks())
	}
}

func TestPerformanceSelectionStaysInTheListAfterAReload(t *testing.T) {
	m, _ := press(NewModel(performanceInventory()), keys("4 end"))
	fewer := performanceInventory()
	fewer.Performance = fewer.Performance[:2]
	m, _ = m.Loaded(fewer, "", nil)
	if rule, ok := m.selectedRule(); !ok || rule.ID != "r-core" {
		t.Fatalf("selected %+v, %v", rule, ok)
	}
}

func TestPerformanceSaysWhenNothingNeedsALook(t *testing.T) {
	m, _ := press(NewModel(fixtureInventory()), keys("4"))
	if screen := screenOf(m, 80, 24); !strings.Contains(screen, "Nothing needs a look.") {
		t.Fatalf("empty tab:\n%s", screen)
	}
}
