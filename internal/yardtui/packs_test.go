package yardtui

import (
	"reflect"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/BSH2409/hunkyard/internal/preferences"
	"github.com/BSH2409/hunkyard/internal/termui"
)

// packInventory is fixtureInventory with r-imported in the Backend pack, a
// muted Backend rule r-muted (shown by the retired filter), every rule's
// layer, and two installed packs: Backend, on, and tidy, off and limited to
// one directory.
func packInventory() preferences.Inventory {
	inventory := fixtureInventory()
	for i, rule := range inventory.Rules {
		inventory.Rules[i].Layer = map[string]string{"global": "global", "repository": "repository"}[rule.ScopeKind]
		if rule.ID == "r-imported" {
			inventory.Rules[i].Pack, inventory.Rules[i].PackTitle, inventory.Rules[i].Layer = "shared-backend", "🧱 Backend", "team_pack"
			inventory.Rules[i].NotDelivered = "displaced_by_personal"
			inventory.Rules[i].Graded = &preferences.RuleGrades{
				Useful: 3.5, NotUseful: 2, Ignored: 1, Ranks: []preferences.RuleRank{{Language: "go", Score: 0.6871}},
			}
		}
	}
	muted := fixtureRule("r-muted", "superseded", "global", "", "api")
	muted.Origin, muted.IsEditable, muted.IsMuted = "team_pack", false, true
	muted.Pack, muted.PackTitle, muted.Layer, muted.NotDelivered = "shared-backend", "🧱 Backend", "team_pack", "muted"
	inventory.Rules = append(inventory.Rules, muted)
	inventory.Packs = []preferences.InventoryPack{
		{Name: "shared-backend", Title: "Backend", Emoji: "🧱", Version: "1.2.0", Rules: 1, Muted: 1, Source: "https://example.test/packs.git", Delivered: 3, Tokens: 45, Displaced: 1},
		{Name: "shared-tidy", Version: "0.3.0", Disabled: true, Source: "/work/packs/tidy", Reach: []string{"/work"}},
		{Name: "repo-milo-0123456789ab", Rules: 2},
	}
	return inventory
}

func TestThousands(t *testing.T) {
	for count, want := range map[int]string{0: "0", 37: "37", 99: "99", 100: "0.1k", 317: "0.3k", 5385: "5.4k", 9949: "9.9k", 9950: "10k", 24650: "25k", 29762: "30k", 1234567: "1235k"} {
		if got := thousands(count); got != want {
			t.Errorf("thousands(%d) = %q, want %q", count, got, want)
		}
	}
}

func TestViewPacksTab(t *testing.T) {
	m, _ := press(NewModel(packInventory()), keys("3"))
	screen := strings.Join(plainScreen(m.View(140, 30)), "\n")
	for _, want := range []string{
		"Packs 3",
		"source    https://example.test/packs.git",
		"hidden    1 rule by personal rules",
		"sent      3 rules to sessions in 7 days · 45 tokens",
		"d disable",
	} {
		if !strings.Contains(screen, want) {
			t.Errorf("packs tab lacks %q:\n%s", want, screen)
		}
	}
	heading, rows := packTable(packInventory().Packs)
	table := []string{stripANSI(termui.Render(heading, false))}
	for _, row := range rows {
		table = append(table, stripANSI(termui.Render(row, false)))
	}
	want := []string{
		"         pack                    rules  muted  sent  tokens  version  reach",
		"on   🧱 Backend                  1      1     3      45  v1.2.0   everywhere",
		"off  shared-tidy                 0      0     0       0  v0.3.0   /work",
		"on   repo-milo-0123456789ab      2      0     0       0           everywhere",
	}
	if !slices.Equal(table, want) {
		t.Errorf("pack table =\n%s\nwant\n%s", strings.Join(table, "\n"), strings.Join(want, "\n"))
	}
	noMutes := packInventory().Packs
	noMutes[0].Muted = 0
	if heading, _ := packTable(noMutes); strings.Contains(stripANSI(termui.Render(heading, false)), "muted") {
		t.Error("the muted column shows while no pack has muted rules")
	}
	empty, _ := press(NewModel(fixtureInventory()), keys("3"))
	if screen := strings.Join(plainScreen(empty.View(100, 20)), "\n"); !strings.Contains(screen, "No packs installed.") {
		t.Errorf("an empty packs tab:\n%s", screen)
	}
	if empty, _ = empty.Update(termui.Key{Rune: 'd'}); empty.message != "No packs are installed." {
		t.Errorf("d with no packs says %q", empty.message)
	}
}

func TestPackActions(t *testing.T) {
	tests := []struct {
		name        string
		keys        []termui.Key
		wantEffect  *Effect
		wantMessage string
	}{
		{name: "disable a pack", keys: keys("3 d"), wantEffect: &Effect{Kind: effectDisablePack, Pack: "shared-backend"}},
		{name: "enable a pack", keys: keys("3 j d"), wantEffect: &Effect{Kind: effectEnablePack, Pack: "shared-tidy"}},
		{name: "a pack without a source", keys: keys("3 end d"), wantMessage: "Only a pack installed from a source can be turned off; remove it with hunkyard preferences pack remove."},
		{name: "enable from the menu", keys: keys("3 j enter enter"), wantEffect: &Effect{Kind: effectEnablePack, Pack: "shared-tidy"}},
		{name: "mute a pack rule", keys: keys("2 j j j j j j z"), wantEffect: &Effect{Kind: effectMute, Pack: "shared-backend", RuleID: "r-imported"}},
		{name: "unmute a muted rule", keys: keys("2 t t t t end z"), wantEffect: &Effect{Kind: effectUnmute, Pack: "shared-backend", RuleID: "r-muted"}},
		{name: "a personal rule cannot be muted", keys: keys("2 z"), wantMessage: "Only a pack rule can be muted."},
		{name: "mute takes one rule", keys: keys("2 j j j j j j space z"), wantMessage: "Mute works on one item at a time; esc clears the marks."},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m, effect := press(NewModel(packInventory()), tc.keys)
			if !reflect.DeepEqual(effect, tc.wantEffect) || m.message != tc.wantMessage {
				t.Fatalf("effect %+v message %q, want %+v %q", effect, m.message, tc.wantEffect, tc.wantMessage)
			}
		})
	}
}

func TestPackDividerWithEmoji(t *testing.T) {
	inventory := packInventory()
	inventory.Packs[1].Emoji = "#️⃣"
	m, _ := press(NewModel(inventory), keys("3"))
	emojiCells := strings.NewReplacer("🧱", "xx", "#️⃣", "xx")
	for _, ln := range plainScreen(m.View(262, 15)) {
		prefix, _, found := strings.Cut(ln, "│")
		if !found {
			continue
		}
		if column := utf8.RuneCountInString(emojiCells.Replace(prefix)); column != 130 {
			t.Errorf("divider at column %d, want 130: %q", column, ln)
		}
	}
}

func TestPackMenuStaysVisibleAfterEnter(t *testing.T) {
	m, _ := press(NewModel(packInventory()), keys("3 enter"))
	for _, height := range []int{3, 4, 5, 12, 30} {
		screen := strings.Join(plainScreen(m.View(80, height)), "\n")
		if !strings.Contains(screen, "▸ Disable") {
			t.Errorf("no selected action at height %d:\n%s", height, screen)
		}
	}
	_, effect := m.Update(termui.Key{Name: "enter"})
	if effect == nil || effect.Kind != effectDisablePack || effect.Pack != "shared-backend" {
		t.Fatalf("selected action = %+v", effect)
	}
}

func TestPackRuleDetailAndMenu(t *testing.T) {
	m, _ := press(NewModel(packInventory()), keys("2 j j j j j j"))
	screen := strings.Join(plainScreen(m.View(140, 34)), "\n")
	for _, want := range []string{"ignored   1 edit broke it while it was in context", "useful    ▮▮▯▯▯ 4 times", "unhelpful 2 times", "base rank go 0.687", "layer     team pack", "not sent  a personal rule hides it", "🧱 Backend", "z mute"} {
		if !strings.Contains(screen, want) {
			t.Errorf("pack rule detail lacks %q:\n%s", want, screen)
		}
	}
	m, _ = m.Update(termui.Key{Name: "enter"})
	if rows := menuRows(m); !slices.Contains(rows, "Mute [z]") || !slices.Contains(rows, readOnlyMessage) {
		t.Fatalf("pack rule menu = %q", rows)
	}
	muted, _ := press(NewModel(packInventory()), keys("2 t t t t end"))
	if hint, _ := actions[slices.IndexFunc(actions, func(a action) bool { return a.key == "z" })].labelsFor(muted); hint != "unmute" {
		t.Fatalf("muted rule hint = %q", hint)
	}
}

func TestPackAndLayerFilters(t *testing.T) {
	ids := func(m Model) []string {
		out := []string{}
		for _, rule := range m.visibleRules() {
			out = append(out, rule.ID)
		}
		return out
	}
	tests := []struct {
		name    string
		keys    []termui.Key
		want    []string
		summary string
	}{
		{"a pack", keys("2 b"), []string{"r-imported"}, "pack 🧱 Backend"},
		{"a pack and its retired rules", keys("2 b t t t t t"), []string{"r-imported", "r-muted"}, "pack 🧱 Backend"},
		{"back to every pack", keys("2 b b"), nil, ""},
		{"the global layer", keys("2 L"), []string{"r-cand", "r-dormant", "r-active", "r-core", "r-conf1", "r-conf2"}, "layer global"},
		{"the repository layer", keys("2 L L"), []string{"r-dup1", "r-dup2"}, "layer repository"},
		{"the pack layer", keys("2 L L L"), []string{"r-imported"}, "layer team pack"},
		{"back to every layer", keys("2 L L L L"), nil, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m, _ := press(NewModel(packInventory()), tc.keys)
			if tc.want == nil {
				if m.packFilter != "" || m.layerFilter != "" {
					t.Fatalf("filters pack %q layer %q, want none", m.packFilter, m.layerFilter)
				}
				return
			}
			if got := ids(m); !slices.Equal(got, tc.want) {
				t.Fatalf("visible = %v, want %v", got, tc.want)
			}
			if header := stripANSI(m.View(160, 30)[0]); !strings.Contains(header, tc.summary) {
				t.Fatalf("header %q lacks %q", header, tc.summary)
			}
		})
	}
	for key, want := range map[string]string{"b": "No rule comes from a pack.", "L": "Every rule ranks in one layer."} {
		if m, _ := press(NewModel(fixtureInventory()), keys("2 "+key)); m.message != want {
			t.Errorf("%s without packs or layers says %q, want %q", key, m.message, want)
		}
	}
	m, _ := press(NewModel(packInventory()), keys("2 b"))
	m.inventory.Rules = m.inventory.Rules[:1]
	if screen := strings.Join(plainScreen(m.View(90, 20)), "\n"); !strings.Contains(screen, "No rules match pack 🧱 Backend; t, o, f, b, L or / change the filters.") {
		t.Fatalf("a pack filter that hides every rule:\n%s", screen)
	}
}
