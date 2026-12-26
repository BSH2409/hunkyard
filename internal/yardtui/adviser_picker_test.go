package yardtui

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/preferences"
	"github.com/BSH2409/hunkyard/internal/termui"
)

var (
	sonnetMedium = preferences.Adviser{Host: "claude", Model: "claude-sonnet-5-6", Effort: "medium"}
	codexDefault = preferences.Adviser{Host: "codex", Model: "gpt-6.2-sol", Effort: "medium"}
	opusHigh     = preferences.Adviser{Host: "claude", Model: "claude-opus-5-6", Effort: "high"}
	fableMedium  = preferences.Adviser{Host: "claude", Model: "claude-fable-5-2", Effort: "medium"}
)

// pickerModel is the fixture Yard running current for auto resolve and
// the polish defaults on its AI, with installed on PATH.
func pickerModel(current preferences.Adviser, installed ...string) Model {
	m := NewModel(fixtureInventory())
	m.adviser, m.installedHosts = current, installed
	if current != (preferences.Adviser{}) {
		polish := config.AdviserDefault(config.AdviserPolish, current.Host)
		m.adviserLabel = current.Label()
		m = withPolish(m, preferences.Adviser{Host: current.Host, Model: polish.Model, Effort: polish.Effort})
	}
	return m
}

func withAutoPolish(m Model, label string) Model {
	m.autoPolishLabel = label
	return m
}

const autoPolishTip = "Tip: auto polish is off. Turn it on to keep rules merged and clearly worded: set preferences_maintenance.polish.auto to true, or press P in the Yard to polish now."

func withPolish(m Model, polish preferences.Adviser) Model {
	m.polishAdviser, m.polishAdviserLabel = polish, polish.Label()
	return m
}

func TestAdviserPickerPreselects(t *testing.T) {
	custom := preferences.Adviser{Host: "codex", Model: "gpt-lab:7", Effort: "low"}
	fablePolish := withPolish(pickerModel(sonnetMedium, "claude", "codex"), fableMedium)
	tests := []struct {
		name       string
		model      Model
		keys       []termui.Key
		wantStep   formStep
		wantOption string
		wantInput  string
	}{
		{name: "both jobs first", model: pickerModel(sonnetMedium, "claude", "codex"), keys: keys("M"), wantStep: stepUse, wantOption: "Auto resolve and Polish"},
		{name: "both: the current AI", model: pickerModel(sonnetMedium, "claude", "codex"), keys: keys("M enter"), wantStep: stepHost, wantOption: "claude"},
		{name: "both: auto resolve's model", model: fablePolish, keys: keys("M enter enter"), wantStep: stepModel, wantOption: "claude-sonnet-5-6"},
		{name: "both: auto resolve's effort", model: withPolish(pickerModel(opusHigh, "claude"), fableMedium), keys: keys("M enter enter enter"), wantStep: stepEffort, wantOption: "high"},
		{name: "auto resolve only: its model", model: fablePolish, keys: keys("M down enter enter"), wantStep: stepModel, wantOption: "claude-sonnet-5-6"},
		{name: "auto resolve only: its effort", model: pickerModel(custom, "codex"), keys: keys("M down enter enter enter enter"), wantStep: stepEffort, wantOption: "low", wantInput: "gpt-lab:7"},
		{name: "polish only skips the AI: its model", model: fablePolish, keys: keys("M end enter"), wantStep: stepModel, wantOption: "claude-fable-5-2"},
		{name: "polish only: its effort", model: fablePolish, keys: keys("M end enter enter"), wantStep: stepEffort, wantOption: "medium"},
		{name: "polish only: its defaults", model: pickerModel(sonnetMedium, "claude"), keys: keys("M end enter enter"), wantStep: stepEffort, wantOption: "high"},
		{name: "a model id of its own", model: pickerModel(custom, "codex"), keys: keys("M enter enter"), wantStep: stepModel, wantOption: otherModel, wantInput: "gpt-lab:7"},
		{name: "a model id of its own in the field", model: pickerModel(custom, "codex"), keys: keys("M enter enter enter"), wantStep: stepText, wantInput: "gpt-lab:7"},
		{name: "another AI takes its default model", model: pickerModel(sonnetMedium, "claude", "codex"), keys: keys("M enter down enter"), wantStep: stepModel, wantOption: "gpt-6.2-sol"},
		{name: "another AI keeps the current effort", model: pickerModel(custom, "claude", "codex"), keys: keys("M enter up enter enter"), wantStep: stepEffort, wantOption: "low"},
		{name: "no adviser: the first installed AI", model: pickerModel(preferences.Adviser{}, "codex"), keys: keys("M enter"), wantStep: stepHost, wantOption: "codex"},
		{name: "no adviser: the default model", model: pickerModel(preferences.Adviser{}, "codex"), keys: keys("M enter enter"), wantStep: stepModel, wantOption: "gpt-6.2-sol"},
		{name: "no adviser: the default effort", model: pickerModel(preferences.Adviser{}, "claude"), keys: keys("M down enter enter enter"), wantStep: stepEffort, wantOption: "medium"},
		{name: "on the Rules tab too", model: pickerModel(sonnetMedium, "claude"), keys: keys("2 M"), wantStep: stepUse, wantOption: "Auto resolve and Polish"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m, effect := press(tc.model, tc.keys)
			f := m.form
			if f.kind != formAdviser || f.step != tc.wantStep || effect != nil {
				t.Fatalf("form %q step %q effect %+v message %q; want the picker at %q", f.kind, f.step, effect, m.message, tc.wantStep)
			}
			if tc.wantOption != "" && f.options[f.choice] != tc.wantOption {
				t.Errorf("selected %q of %q, want %q", f.options[f.choice], f.options, tc.wantOption)
			}
			if f.input != tc.wantInput {
				t.Errorf("model id field = %q, want %q", f.input, tc.wantInput)
			}
		})
	}
}

func TestAdviserPickerChooses(t *testing.T) {
	both := pickerModel(sonnetMedium, "claude", "codex")
	chose := func(use config.AdviserUse, adviser preferences.Adviser) *Effect {
		return &Effect{Kind: effectChooseAdviser, Adviser: adviser, AdviserFor: use}
	}
	tests := []struct {
		name        string
		model       Model
		keys        []termui.Key
		wantEffect  *Effect
		wantStep    formStep // where a refusal leaves the picker
		wantMessage string
	}{
		{name: "enter through: both jobs on the current choice", model: both, keys: keys("M enter enter enter enter"), wantEffect: chose(config.AdviserForBoth, sonnetMedium)},
		{name: "both jobs on fable", model: both, keys: keys("M enter enter down down enter enter"), wantEffect: chose(config.AdviserForBoth, fableMedium)},
		{
			name: "auto resolve only, another model and effort", model: both, keys: keys("M down enter enter down down enter up up enter"),
			wantEffect: chose(config.AdviserForResolve, preferences.Adviser{Host: "claude", Model: "claude-fable-5-2", Effort: "low"}),
		},
		{name: "auto resolve only on the other AI", model: both, keys: keys("M down enter down enter enter enter"), wantEffect: chose(config.AdviserForResolve, codexDefault)},
		{name: "polish only on the current AI", model: both, keys: keys("M end enter down enter up enter"), wantEffect: chose(config.AdviserForPolish, fableMedium)},
		{
			name: "a model id typed in", model: both, keys: slices.Concat(keys("M enter enter end enter"), typed("claude-next_2.1:beta"), keys("enter down enter")),
			wantEffect: chose(config.AdviserForBoth, preferences.Adviser{Host: "claude", Model: "claude-next_2.1:beta", Effort: "high"}),
		},
		{
			name: "a model id pasted in for polish", model: both, keys: slices.Concat(keys("M end enter end enter"), pasted("claude-x"), keys("enter enter")),
			wantEffect: chose(config.AdviserForPolish, preferences.Adviser{Host: "claude", Model: "claude-x", Effort: "high"}),
		},
		{
			name: "an AI not installed cannot be chosen", model: pickerModel(sonnetMedium, "claude"), keys: keys("M enter down enter"),
			wantStep: stepHost, wantMessage: "codex is not installed; install it or choose another AI.",
		},
		{name: "polish only needs an AI", model: pickerModel(preferences.Adviser{}), keys: keys("M end enter"), wantStep: stepUse, wantMessage: noPolishAdviserMessage},
		{name: "a model id with a space", model: both, keys: slices.Concat(keys("M enter enter end enter"), typed("claude next"), keys("enter")), wantStep: stepText, wantMessage: invalidModelMessage},
		{name: "a model id like an option", model: both, keys: slices.Concat(keys("M enter enter end enter"), typed("-p"), keys("enter")), wantStep: stepText, wantMessage: invalidModelMessage},
		{name: "a model id with a slash", model: both, keys: slices.Concat(keys("M enter enter end enter"), typed("a/b"), keys("enter")), wantStep: stepText, wantMessage: invalidModelMessage},
		{name: "an empty model id", model: both, keys: keys("M enter enter end enter enter"), wantStep: stepText, wantMessage: emptyModelMessage},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m, effect := press(tc.model, tc.keys)
			if !reflect.DeepEqual(effect, tc.wantEffect) {
				t.Fatalf("effect = %+v, want %+v", effect, tc.wantEffect)
			}
			if tc.wantEffect != nil {
				if m.form.kind != "" {
					t.Fatalf("the picker stayed open at %q", m.form.step)
				}
				return
			}
			if m.form.kind != formAdviser || m.form.step != tc.wantStep || m.message != tc.wantMessage {
				t.Fatalf("form %q step %q message %q; want step %q and %q", m.form.kind, m.form.step, m.message, tc.wantStep, tc.wantMessage)
			}
		})
	}
}

func TestAdviserPickerCancels(t *testing.T) {
	for _, sequence := range []string{"M esc", "M enter esc", "M enter enter esc", "M enter enter end enter esc", "M enter enter enter esc", "M end enter esc", "M end enter enter esc"} {
		t.Run(sequence, func(t *testing.T) {
			m, effect := press(pickerModel(sonnetMedium, "claude", "codex"), keys(sequence))
			if effect != nil || m.form.kind != "" || m.adviser != sonnetMedium {
				t.Fatalf("effect %+v, form %q, adviser %+v; want the picker closed with nothing chosen", effect, m.form.kind, m.adviser)
			}
		})
	}
}

func TestAdviserPickerIsRefusedDuringARun(t *testing.T) {
	running, _ := press(pickerModel(sonnetMedium, "claude"), keys("A"))
	if running.resolve.phase != resolveRunning {
		t.Fatalf("phase %d, want a run", running.resolve.phase)
	}
	if m, effect := running.Update(termui.KeyNamed("M")); m.form.kind != "" || effect != nil || m.resolve.phase != resolveRunning {
		t.Fatalf("M during a run: form %q, effect %+v, phase %d", m.form.kind, effect, m.resolve.phase)
	}
	if m, effect := running.dispatch("M"); m.form.kind != "" || effect != nil || m.message != resolveRunningRefusal {
		t.Fatalf("dispatching M during a run: form %q, effect %+v, message %q", m.form.kind, effect, m.message)
	}
}

func TestAdviserChosen(t *testing.T) {
	codexPolish := preferences.Adviser{Host: "codex", Model: "gpt-6.2-sol", Effort: "high"}
	haikuLow := preferences.Adviser{Host: "claude", Model: "claude-haiku-5-5", Effort: "low"}
	tests := []struct {
		name            string
		use             config.AdviserUse
		resolve, polish preferences.Adviser
		err             error
		wantMessage     string
		wantResolve     preferences.Adviser
		wantPolish      preferences.Adviser
	}{
		{
			name: "both jobs", use: config.AdviserForBoth, resolve: fableMedium, polish: fableMedium,
			wantMessage: "Auto resolve and Polish now use claude · claude-fable-5-2 · medium.", wantResolve: fableMedium, wantPolish: fableMedium,
		},
		{
			name: "auto resolve on the same AI", use: config.AdviserForResolve, resolve: haikuLow, polish: opusHigh,
			wantMessage: "Auto resolve now uses claude · claude-haiku-5-5 · low.", wantResolve: haikuLow, wantPolish: opusHigh,
		},
		{
			name: "auto resolve on another AI moves Polish", use: config.AdviserForResolve, resolve: codexDefault, polish: codexPolish,
			wantMessage: "Auto resolve now uses codex · gpt-6.2-sol · medium; Polish uses codex · gpt-6.2-sol · high.", wantResolve: codexDefault, wantPolish: codexPolish,
		},
		{
			name: "polish only", use: config.AdviserForPolish, resolve: sonnetMedium, polish: fableMedium,
			wantMessage: "Polish now uses claude · claude-fable-5-2 · medium.", wantResolve: sonnetMedium, wantPolish: fableMedium,
		},
		{
			name: "a failed write keeps both", use: config.AdviserForBoth, resolve: sonnetMedium, polish: opusHigh, err: errors.New("parsing ~/.hunkyard.config.json: invalid character"),
			wantMessage: "AI and model not saved: parsing ~/.hunkyard.config.json: invalid character", wantResolve: sonnetMedium, wantPolish: opusHigh,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			before := pickerModel(sonnetMedium, "claude", "codex")
			before.adviserProblem = "stale problem"
			if tc.err != nil {
				before.adviserProblem = ""
			}
			m, _ := before.AdviserChosen(tc.use, tc.resolve, tc.polish, tc.err)
			if m.message != tc.wantMessage {
				t.Errorf("message = %q, want %q", m.message, tc.wantMessage)
			}
			if m.adviser != tc.wantResolve || m.adviserLabel != tc.wantResolve.Label() || m.polishAdviser != tc.wantPolish || m.polishAdviserLabel != tc.wantPolish.Label() {
				t.Errorf("advisers %q and %q, want %q and %q", m.adviserLabel, m.polishAdviserLabel, tc.wantResolve.Label(), tc.wantPolish.Label())
			}
			if tc.err == nil && m.adviserProblem != "" {
				t.Errorf("the problem %q outlived a switch", m.adviserProblem)
			}
		})
	}
}

func TestViewAdviserPicker(t *testing.T) {
	codex := pickerModel(codexDefault, "claude", "codex")
	saved := func(use config.AdviserUse, resolve, polish preferences.Adviser) Model {
		m, _ := pickerModel(sonnetMedium, "claude", "codex").AdviserChosen(use, resolve, polish, nil)
		return m
	}
	// A footer message is cut at 60 columns, so the saved cases look for
	// what fits there.
	tests := []struct {
		name    string
		model   Model
		keys    []termui.Key
		want    []string // each on some line, in this order
		wantNot []string
		sizes   [][2]int // nil: 120×34, 80×24 and 60×18
	}{
		{
			name: "use step", model: pickerModel(sonnetMedium, "claude"), keys: keys("M"),
			want:    []string{"AI and model · use for", "▸ Auto resolve and Polish", "  Auto resolve only", "  Polish only", "↑↓ move   enter choose   esc cancel"},
			wantNot: []string{"no AI yet"},
		},
		{name: "use step without an AI", model: pickerModel(preferences.Adviser{}), keys: keys("M"), want: []string{"  Polish only  no AI yet"}},
		{
			name: "AI step", model: pickerModel(sonnetMedium, "claude"), keys: keys("M enter"),
			want: []string{"AI and model for auto resolve and Polish · which AI?", "▸ claude", "  codex  not installed"},
		},
		{
			name: "both: each job's default in words", model: pickerModel(sonnetMedium, "claude"), keys: keys("M enter enter"),
			want: []string{
				"AI and model for auto resolve and Polish · which model?", "  claude-haiku-5-5", "▸ claude-sonnet-5-6  default for auto resolve",
				"  claude-opus-5-6  default for polish", "  claude-fable-5-2", "  " + otherModel,
			},
		},
		{name: "both on codex: one default", model: codex, keys: keys("M enter enter"), want: []string{"▸ gpt-6.2-sol  default", "  gpt-6.1-sol"}, wantNot: []string{"default for"}},
		{
			name: "both: each job's default effort", model: pickerModel(sonnetMedium, "claude"), keys: keys("M enter enter enter"),
			want: []string{"AI and model for auto resolve and Polish · which effort?", "  low", "▸ medium  default for auto resolve", "  high  default for polish"},
		},
		{
			name: "auto resolve only", model: pickerModel(sonnetMedium, "claude"), keys: keys("M down enter enter"),
			want: []string{"AI and model for auto resolve · which model?", "▸ claude-sonnet-5-6  default"}, wantNot: []string{"default for"},
		},
		{
			name: "polish only names its AI", model: pickerModel(sonnetMedium, "claude"), keys: keys("M end enter"),
			want: []string{"Model for Polish on claude · which model?", "  claude-sonnet-5-6", "▸ claude-opus-5-6  default"}, wantNot: []string{"default for"},
		},
		{
			name: "polish only effort", model: pickerModel(sonnetMedium, "claude"), keys: keys("M end enter enter"),
			want: []string{"Model for Polish on claude · which effort?", "  medium", "▸ high  default"},
		},
		{
			name: "model id field", model: pickerModel(sonnetMedium, "claude"), keys: slices.Concat(keys("M enter enter end enter"), typed("claude-x")),
			want: []string{"AI and model for auto resolve and Polish", "model: claude-x█", "enter confirm   esc cancel"}, wantNot: []string{"/240"},
		},
		{name: "saved for both", model: saved(config.AdviserForBoth, fableMedium, fableMedium), want: []string{"Auto resolve and Polish now use claude"}},
		{name: "saved for auto resolve", model: saved(config.AdviserForResolve, fableMedium, opusHigh), want: []string{"Auto resolve now uses claude · claude-f"}},
		{name: "saved for polish", model: saved(config.AdviserForPolish, sonnetMedium, fableMedium), want: []string{"Polish now uses claude · claude-fable-5"}},
		{
			name: "saved for auto resolve on another AI", model: saved(config.AdviserForResolve, codexDefault, preferences.Adviser{Host: "codex", Model: "gpt-6.2-sol", Effort: "high"}),
			want: []string{"Auto resolve now uses codex · gpt-6.2-sol · medium; Polish uses"}, sizes: [][2]int{{120, 34}},
		},
		{
			name: "help names both advisers", model: withPolish(pickerModel(sonnetMedium, "claude"), fableMedium), keys: keys("?"),
			// 60×18 is too short for help's last lines.
			want: []string{"M model", "auto resolve: claude · claude-sonnet-5-6 · medium", "polish: claude · claude-fable-5-2 · medium"}, sizes: [][2]int{{120, 34}, {80, 24}},
		},
		{name: "help without an adviser", model: pickerModel(preferences.Adviser{}), keys: keys("?"), want: []string{"auto resolve: none", "polish: none", "auto polish: off"}, sizes: [][2]int{{120, 36}, {80, 27}}},
		{
			name: "help says when auto polish runs", model: withAutoPolish(pickerModel(sonnetMedium, "claude"), "next in 5h"), keys: keys("?"),
			want: []string{"polish: claude · claude-opus-5-6 · high", "auto polish: next in 5h"}, sizes: [][2]int{{120, 36}, {80, 27}},
		},
		{
			name: "help suggests auto polish while it is off", model: func() Model {
				m := withAutoPolish(pickerModel(sonnetMedium, "claude"), "off")
				m.autoPolishTip = autoPolishTip
				return m
			}(), keys: keys("?"),
			want: []string{"auto polish: off", "Tip: auto polish is off.", "preferences_maintenance.polish.auto"}, sizes: [][2]int{{120, 39}},
		},
		{
			name: "help without the tip", model: withAutoPolish(pickerModel(sonnetMedium, "claude"), "off"), keys: keys("?"),
			want: []string{"auto polish: off"}, wantNot: []string{"Tip:"}, sizes: [][2]int{{120, 36}},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m, _ := press(tc.model, tc.keys)
			sizes := tc.sizes
			if sizes == nil {
				sizes = [][2]int{{120, 34}, {80, 24}, {60, 18}}
			}
			for _, size := range sizes {
				lines := plainScreen(m.View(size[0], size[1]))
				screen := strings.Join(lines, "\n")
				at := 0
				for _, want := range tc.want {
					found := slices.IndexFunc(lines[at:], func(line string) bool { return strings.Contains(line, want) })
					if found < 0 {
						t.Fatalf("%v: missing %q after line %d:\n%s", size, want, at, screen)
					}
					at += found
				}
				for _, unwanted := range tc.wantNot {
					if strings.Contains(screen, unwanted) {
						t.Fatalf("%v: unexpected %q:\n%s", size, unwanted, screen)
					}
				}
			}
		})
	}
}

// The browse footer offers M on its global side on both tabs, and shows
// it on Suggestions at 120 columns on a duplicate, where a conflict's longer
// keys leave it no room.
func TestFooterOffersTheModelKey(t *testing.T) {
	for _, tab := range []string{"1", "2"} {
		m, _ := press(pickerModel(sonnetMedium, "claude"), keys(tab))
		if _, trailing := m.browseHints(); !slices.Contains(trailing, termui.KeyHint{Key: "M", Label: "model"}) {
			t.Errorf("tab %s: global hints %v lack M model", tab, trailing)
		}
	}
	m, _ := press(pickerModel(sonnetMedium, "claude"), keys("j"))
	if footer := plainScreen(m.View(120, 34))[33]; !strings.Contains(footer, "* resolve all   M model") {
		t.Errorf("footer %q lacks M model", footer)
	}
}

// adviserCurator is the fixture inventory behind the advisingStore the
// Yard runs, so the loop's switch goes through the real store.
type adviserCurator struct {
	*loopCurator
	store *advisingStore
}

func (c adviserCurator) Advise(ctx context.Context, key string, progress func(preferences.AdviceEvent)) (preferences.Advice, error) {
	return c.store.Advise(ctx, key, progress)
}
func (c adviserCurator) AdviserLabel() (string, error) { return c.store.AdviserLabel() }
func (c adviserCurator) AdviserSetup() (preferences.Adviser, preferences.Adviser, []string) {
	return c.store.AdviserSetup()
}
func (c adviserCurator) SwitchAdviser(use config.AdviserUse, adviser preferences.Adviser) error {
	return c.store.SwitchAdviser(use, adviser)
}

func TestLoopSwitchesTheAdviser(t *testing.T) {
	tests := []struct {
		name        string
		saveErr     error
		wantMessage string
		wantAdvised preferences.Adviser
		wantLogin   string
	}{
		{
			name: "saves and switches", wantMessage: "Auto resolve now uses codex · gpt-6.2-sol · medium; Polish uses codex · gpt-6.2-sol · high.",
			wantAdvised: codexDefault, wantLogin: "codex login",
		},
		{name: "a failed write keeps the adviser", saveErr: errors.New("disk full"), wantMessage: "AI and model not saved: disk full", wantAdvised: sonnetMedium, wantLogin: "claude auth login"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			saved, advised := []string{}, make(chan preferences.Adviser, 1)
			store := &advisingStore{
				installed: []string{"claude", "codex"},
				adviser:   sonnetMedium,
				save: func(use config.AdviserUse, host, model, effort string) error {
					saved = append(saved, strings.Join([]string{string(use), host, model, effort}, " "))
					return tc.saveErr
				},
				advise: func(_ context.Context, adviser preferences.Adviser, key string, _ func(preferences.AdviceEvent)) (preferences.Advice, error) {
					advised <- adviser
					return preferences.Advice{SuggestionKey: key, Action: "leave", Reason: "unsure"}, nil
				},
			}
			curator := adviserCurator{&loopCurator{inventories: []preferences.Inventory{fixtureInventory()}}, store}
			var out screenLog
			keyInput, result := running(curator, nil, &out)
			out.waitFor(t, "* resolve all")
			for _, key := range keys("M down enter down enter enter enter") {
				keyInput <- key
			}
			out.waitFor(t, tc.wantMessage)
			keyInput <- termui.Key{Rune: 'A'}
			out.waitFor(t, "Resolving with "+tc.wantAdvised.Label())
			out.waitFor(t, "LEFT AS IS")
			close(keyInput)
			finishedLoop(t, result)
			if want := []string{"resolve codex gpt-6.2-sol medium"}; !slices.Equal(saved, want) {
				t.Errorf("saved %q, want %q", saved, want)
			}
			if got := <-advised; got != tc.wantAdvised {
				t.Errorf("A ran %+v, want %+v", got, tc.wantAdvised)
			}
			if login := strings.Join(store.loginCommand().Args, " "); login != tc.wantLogin {
				t.Errorf("login = %q, want %q", login, tc.wantLogin)
			}
		})
	}
}

// M then P: Polish runs what the picker chose for it, and its title names
// the polish label.
func TestLoopPolishesWithThePickersChoice(t *testing.T) {
	tests := []struct {
		name        string
		keys        string
		wantMessage string
		wantPolish  preferences.Adviser
	}{
		{name: "both jobs on fable", keys: "M enter enter down down enter enter", wantMessage: "Auto resolve and Polish now use claude · claude-fable-5-2 · medium.", wantPolish: fableMedium},
		{name: "polish only on fable", keys: "M end enter down enter up enter", wantMessage: "Polish now uses claude · claude-fable-5-2 · medium.", wantPolish: fableMedium},
		{name: "auto resolve only leaves Polish", keys: "M down enter enter up enter enter", wantMessage: "Auto resolve now uses claude · claude-haiku-5-5 · medium.", wantPolish: opusHigh},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ran := make(chan preferences.Adviser, 1)
			store := &advisingStore{
				installed: []string{"claude", "codex"},
				adviser:   sonnetMedium,
				setting:   config.PreferencesAdviser{Host: "claude", Model: "claude-sonnet-5-6", Effort: "medium"},
				save:      func(config.AdviserUse, string, string, string) error { return nil },
				polish: func(_ context.Context, adviser preferences.Adviser, _ preferences.PolishScope, _ func(preferences.AdviceEvent)) (preferences.PolishResult, error) {
					ran <- adviser
					return preferences.PolishResult{Rules: 4}, nil
				},
			}
			curator := polishStoreCurator{adviserCurator{&loopCurator{inventories: []preferences.Inventory{polishInventory()}}, store}}
			var out screenLog
			keyInput, result := running(curator, nil, &out)
			out.waitFor(t, "M model")
			for _, key := range keys(tc.keys) {
				keyInput <- key
			}
			out.waitFor(t, tc.wantMessage)
			for _, key := range keys("2 o P") {
				keyInput <- key
			}
			out.waitFor(t, "Polishing with "+tc.wantPolish.Label())
			out.waitFor(t, "LEFT AS IS")
			close(keyInput)
			finishedLoop(t, result)
			if got := <-ran; got != tc.wantPolish {
				t.Fatalf("polished with %+v, want %+v", got, tc.wantPolish)
			}
		})
	}
}

func TestAdvisingStoreSwitch(t *testing.T) {
	problem := errors.New("claude is set in preferences_adviser but is not installed")
	both := []string{"claude", "codex"}
	tests := []struct {
		name            string
		store           *advisingStore
		use             config.AdviserUse
		choice          preferences.Adviser
		saveErr         error
		wantErr         string
		wantLabel       string
		wantPolishLabel string
		wantSaves       int
	}{
		{
			name: "auto resolve only", store: &advisingStore{installed: both, adviser: sonnetMedium}, use: config.AdviserForResolve, choice: codexDefault,
			wantLabel: "codex · gpt-6.2-sol · medium", wantPolishLabel: "codex · gpt-6.2-sol · high", wantSaves: 1,
		},
		{
			name: "both jobs", store: &advisingStore{installed: both, adviser: sonnetMedium}, use: config.AdviserForBoth, choice: fableMedium,
			wantLabel: fableMedium.Label(), wantPolishLabel: fableMedium.Label(), wantSaves: 1,
		},
		{
			name: "polish only keeps auto resolve", store: &advisingStore{installed: both, adviser: sonnetMedium, setting: config.PreferencesAdviser{Host: "claude"}}, use: config.AdviserForPolish, choice: fableMedium,
			wantLabel: sonnetMedium.Label(), wantPolishLabel: fableMedium.Label(), wantSaves: 1,
		},
		{
			name: "clears the problem", store: &advisingStore{installed: []string{"codex"}, problem: problem}, use: config.AdviserForResolve, choice: codexDefault,
			wantLabel: "codex · gpt-6.2-sol · medium", wantPolishLabel: "codex · gpt-6.2-sol · high", wantSaves: 1,
		},
		{
			name: "a failed write keeps the advisers", store: &advisingStore{installed: both, adviser: sonnetMedium}, use: config.AdviserForBoth, choice: codexDefault, saveErr: errors.New("disk full"),
			wantErr: "disk full", wantLabel: sonnetMedium.Label(), wantPolishLabel: opusHigh.Label(), wantSaves: 1,
		},
		{
			name: "an AI not installed is refused unsaved", store: &advisingStore{installed: []string{"claude"}, adviser: sonnetMedium}, use: config.AdviserForResolve, choice: codexDefault,
			wantErr: "codex is not installed", wantLabel: sonnetMedium.Label(), wantPolishLabel: opusHigh.Label(),
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			saves := 0
			tc.store.save = func(config.AdviserUse, string, string, string) error { saves++; return tc.saveErr }
			err := tc.store.SwitchAdviser(tc.use, tc.choice)
			if tc.wantErr == "" && err != nil || tc.wantErr != "" && (err == nil || err.Error() != tc.wantErr) {
				t.Fatalf("err = %v, want %q", err, tc.wantErr)
			}
			label, _ := tc.store.AdviserLabel()
			polishLabel, _ := tc.store.PolishAdviserLabel()
			if label != tc.wantLabel || polishLabel != tc.wantPolishLabel || saves != tc.wantSaves {
				t.Fatalf("labels %q and %q after %d saves, want %q and %q after %d", label, polishLabel, saves, tc.wantLabel, tc.wantPolishLabel, tc.wantSaves)
			}
			resolve, polish, installed := tc.store.AdviserSetup()
			if resolve.Label() != tc.wantLabel || polish.Label() != tc.wantPolishLabel || !slices.Equal(installed, tc.store.installed) {
				t.Fatalf("setup = %+v, %+v, %v", resolve, polish, installed)
			}
		})
	}
}
