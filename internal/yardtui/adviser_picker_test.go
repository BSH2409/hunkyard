package yardtui

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/BSH2409/hunkyard/internal/preferences"
)

var (
	sonnetMedium = preferences.Adviser{Host: "claude", Model: "claude-sonnet-5-5", Effort: "medium"}
	codexDefault = preferences.Adviser{Host: "codex", Model: "gpt-6.2-sol", Effort: "medium"}
)

// pickerModel is the fixture Yard running current, with installed on PATH.
func pickerModel(current preferences.Adviser, installed ...string) Model {
	m := NewModel(fixtureInventory())
	m.adviser, m.installedHosts = current, installed
	if current != (preferences.Adviser{}) {
		m.adviserLabel = current.Label()
	}
	return m
}

func TestAdviserPickerPreselects(t *testing.T) {
	custom := preferences.Adviser{Host: "codex", Model: "gpt-lab:7", Effort: "low"}
	tests := []struct {
		name       string
		model      Model
		keys       []Key
		wantStep   formStep
		wantOption string
		wantInput  string
	}{
		{name: "the current AI", model: pickerModel(sonnetMedium, "claude", "codex"), keys: keys("M"), wantStep: stepHost, wantOption: "claude"},
		{name: "the current model", model: pickerModel(sonnetMedium, "claude", "codex"), keys: keys("M enter"), wantStep: stepModel, wantOption: "claude-sonnet-5-5"},
		{name: "the current effort", model: pickerModel(preferences.Adviser{Host: "claude", Model: "claude-opus-5-5", Effort: "high"}, "claude"), keys: keys("M enter enter"), wantStep: stepEffort, wantOption: "high"},
		{name: "a model id of its own", model: pickerModel(custom, "codex"), keys: keys("M enter"), wantStep: stepModel, wantOption: otherModel, wantInput: "gpt-lab:7"},
		{name: "a model id of its own in the field", model: pickerModel(custom, "codex"), keys: keys("M enter enter"), wantStep: stepText, wantInput: "gpt-lab:7"},
		{name: "another AI takes its default model", model: pickerModel(sonnetMedium, "claude", "codex"), keys: keys("M down enter"), wantStep: stepModel, wantOption: "gpt-6.2-sol"},
		{name: "another AI keeps the current effort", model: pickerModel(custom, "claude", "codex"), keys: keys("M up enter enter"), wantStep: stepEffort, wantOption: "low"},
		{name: "no adviser: the first installed AI", model: pickerModel(preferences.Adviser{}, "codex"), keys: keys("M"), wantStep: stepHost, wantOption: "codex"},
		{name: "no adviser: the default model", model: pickerModel(preferences.Adviser{}, "codex"), keys: keys("M enter"), wantStep: stepModel, wantOption: "gpt-6.2-sol"},
		{name: "no adviser: the default effort", model: pickerModel(preferences.Adviser{}, "claude"), keys: keys("M enter enter"), wantStep: stepEffort, wantOption: "medium"},
		{name: "on the Rules tab too", model: pickerModel(sonnetMedium, "claude"), keys: keys("2 M"), wantStep: stepHost, wantOption: "claude"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m, effect := press(tc.model, tc.keys)
			f := m.form
			if f.kind != formAdviser || f.step != tc.wantStep || effect != nil {
				t.Fatalf("form %q step %q effect %+v; want the picker at %q", f.kind, f.step, effect, tc.wantStep)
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
	tests := []struct {
		name        string
		model       Model
		keys        []Key
		wantEffect  *Effect
		wantStep    formStep // where a refusal leaves the picker
		wantMessage string
	}{
		{name: "enter through keeps the choice", model: both, keys: keys("M enter enter enter"), wantEffect: &Effect{Kind: effectChooseAdviser, Adviser: sonnetMedium}},
		{
			name: "another model and effort", model: both, keys: keys("M enter down down enter up up enter"),
			wantEffect: &Effect{Kind: effectChooseAdviser, Adviser: preferences.Adviser{Host: "claude", Model: "claude-fable-5-2", Effort: "low"}},
		},
		{name: "the other AI", model: both, keys: keys("M down enter enter enter"), wantEffect: &Effect{Kind: effectChooseAdviser, Adviser: codexDefault}},
		{
			name: "a model id typed in", model: both, keys: slices.Concat(keys("M enter end enter"), typed("claude-next_2.1:beta"), keys("enter down enter")),
			wantEffect: &Effect{Kind: effectChooseAdviser, Adviser: preferences.Adviser{Host: "claude", Model: "claude-next_2.1:beta", Effort: "high"}},
		},
		{
			name: "a model id pasted in", model: both, keys: slices.Concat(keys("M enter end enter"), pasted("claude-x"), keys("enter enter")),
			wantEffect: &Effect{Kind: effectChooseAdviser, Adviser: preferences.Adviser{Host: "claude", Model: "claude-x", Effort: "medium"}},
		},
		{
			name: "an AI not installed cannot be chosen", model: pickerModel(sonnetMedium, "claude"), keys: keys("M down enter"),
			wantStep: stepHost, wantMessage: "codex is not installed; install it or choose another AI.",
		},
		{name: "a model id with a space", model: both, keys: slices.Concat(keys("M enter end enter"), typed("claude next"), keys("enter")), wantStep: stepText, wantMessage: invalidModelMessage},
		{name: "a model id like an option", model: both, keys: slices.Concat(keys("M enter end enter"), typed("-p"), keys("enter")), wantStep: stepText, wantMessage: invalidModelMessage},
		{name: "a model id with a slash", model: both, keys: slices.Concat(keys("M enter end enter"), typed("a/b"), keys("enter")), wantStep: stepText, wantMessage: invalidModelMessage},
		{name: "an empty model id", model: both, keys: keys("M enter end enter enter"), wantStep: stepText, wantMessage: emptyModelMessage},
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
	for _, sequence := range []string{"M esc", "M enter esc", "M enter end enter esc", "M enter enter esc"} {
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
	if m, effect := running.Update(keyFor("M")); m.form.kind != "" || effect != nil || m.resolve.phase != resolveRunning {
		t.Fatalf("M during a run: form %q, effect %+v, phase %d", m.form.kind, effect, m.resolve.phase)
	}
	if m, effect := running.dispatch("M"); m.form.kind != "" || effect != nil || m.message != resolveRunningRefusal {
		t.Fatalf("dispatching M during a run: form %q, effect %+v, message %q", m.form.kind, effect, m.message)
	}
}

func TestAdviserChosen(t *testing.T) {
	before := pickerModel(sonnetMedium, "claude", "codex")
	switched, _ := before.AdviserChosen(codexDefault, codexDefault.Label(), nil)
	if switched.adviser != codexDefault || switched.adviserLabel != "codex · gpt-6.2-sol · medium" || switched.message != "Auto resolve now uses codex · gpt-6.2-sol · medium." {
		t.Fatalf("adviser %+v, label %q, message %q", switched.adviser, switched.adviserLabel, switched.message)
	}
	kept, _ := before.AdviserChosen(codexDefault, sonnetMedium.Label(), errors.New("parsing ~/.hunkyard.config.json: invalid character"))
	if kept.adviser != sonnetMedium || kept.adviserLabel != sonnetMedium.Label() || kept.message != "AI and model not saved: parsing ~/.hunkyard.config.json: invalid character" {
		t.Fatalf("adviser %+v, label %q, message %q", kept.adviser, kept.adviserLabel, kept.message)
	}
	unavailable := pickerModel(preferences.Adviser{}, "codex")
	unavailable.adviserProblem = "claude is set in preferences_adviser but is not installed"
	if fixed, _ := unavailable.AdviserChosen(codexDefault, codexDefault.Label(), nil); fixed.adviserProblem != "" {
		t.Fatalf("the problem %q outlived a switch", fixed.adviserProblem)
	}
}

func TestViewAdviserPicker(t *testing.T) {
	tests := []struct {
		name    string
		model   Model
		keys    []Key
		want    []string // each on some line, in this order
		wantNot []string
		sizes   [][2]int // nil: 120×34, 80×24 and 60×18
	}{
		{
			name: "AI step", model: pickerModel(sonnetMedium, "claude"), keys: keys("M"),
			want: []string{"AI and model · which AI?", "▸ claude", "  codex  not installed", "↑↓ move   enter choose   esc cancel"},
		},
		{
			name: "model step", model: pickerModel(sonnetMedium, "claude"), keys: keys("M enter"),
			want: []string{"AI and model · which model?", "  claude-haiku-5-5", "▸ claude-sonnet-5-5  default", "  claude-opus-5-5", "  claude-fable-5-2", "  " + otherModel},
		},
		{
			name: "model id field", model: pickerModel(sonnetMedium, "claude"), keys: slices.Concat(keys("M enter end enter"), typed("claude-x")),
			want: []string{"AI and model", "model: claude-x█", "enter confirm   esc cancel"}, wantNot: []string{"/240"},
		},
		{
			name: "effort step", model: pickerModel(sonnetMedium, "claude"), keys: keys("M enter down enter"),
			want: []string{"AI and model · which effort?", "  low", "▸ medium  default", "  high"},
		},
		{
			name: "saved", model: func() Model {
				m, _ := pickerModel(sonnetMedium, "claude", "codex").AdviserChosen(codexDefault, codexDefault.Label(), nil)
				return m
			}(),
			want: []string{"Auto resolve now uses codex · gpt-6.2-s"},
		},
		{
			name: "help names the adviser", model: pickerModel(sonnetMedium, "claude"), keys: keys("?"),
			// 60×18 is too short for help's last lines.
			want: []string{"M model", "auto resolve: claude · claude-sonnet-5-5 · medium"}, sizes: [][2]int{{120, 34}, {80, 24}},
		},
		{name: "help without an adviser", model: pickerModel(preferences.Adviser{}), keys: keys("?"), want: []string{"auto resolve: none"}, sizes: [][2]int{{120, 34}, {80, 24}}},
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
// it on the inbox's at 120 columns.
func TestFooterOffersTheModelKey(t *testing.T) {
	for _, tab := range []string{"1", "2"} {
		m, _ := press(pickerModel(sonnetMedium, "claude"), keys(tab))
		if _, trailing := m.browseHints(); !slices.Contains(trailing, keyHint{"M", "model"}) {
			t.Errorf("tab %s: global hints %v lack M model", tab, trailing)
		}
	}
	m := pickerModel(sonnetMedium, "claude")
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
func (c adviserCurator) AdviserSetup() (preferences.Adviser, []string) {
	return c.store.AdviserSetup()
}
func (c adviserCurator) SwitchAdviser(adviser preferences.Adviser) error {
	return c.store.SwitchAdviser(adviser)
}

func TestLoopSwitchesTheAdviser(t *testing.T) {
	tests := []struct {
		name        string
		saveErr     error
		wantMessage string
		wantAdvised preferences.Adviser
		wantLogin   string
	}{
		{name: "saves and switches", wantMessage: "Auto resolve now uses codex · gpt-6.2-sol · medium.", wantAdvised: codexDefault, wantLogin: "codex login"},
		{name: "a failed write keeps the adviser", saveErr: errors.New("disk full"), wantMessage: "AI and model not saved: disk full", wantAdvised: sonnetMedium, wantLogin: "claude auth login"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			saved, advised := []string{}, make(chan preferences.Adviser, 1)
			store := &advisingStore{
				installed: []string{"claude", "codex"},
				adviser:   sonnetMedium,
				save: func(host, model, effort string) error {
					saved = append(saved, host+" "+model+" "+effort)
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
			out.waitFor(t, "M model")
			for _, key := range keys("M down enter enter enter") {
				keyInput <- key
			}
			out.waitFor(t, tc.wantMessage)
			keyInput <- Key{Rune: 'A'}
			out.waitFor(t, "Resolving with "+tc.wantAdvised.Label())
			out.waitFor(t, "LEFT AS IS")
			close(keyInput)
			finishedLoop(t, result)
			if want := []string{"codex gpt-6.2-sol medium"}; !slices.Equal(saved, want) {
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

func TestAdvisingStoreSwitch(t *testing.T) {
	problem := errors.New("claude is set in preferences_adviser but is not installed")
	tests := []struct {
		name      string
		store     *advisingStore
		choice    preferences.Adviser
		saveErr   error
		wantErr   string
		wantLabel string
		wantSaves int
	}{
		{name: "switches", store: &advisingStore{installed: []string{"claude", "codex"}, adviser: sonnetMedium}, choice: codexDefault, wantLabel: "codex · gpt-6.2-sol · medium", wantSaves: 1},
		{name: "clears the problem", store: &advisingStore{installed: []string{"codex"}, problem: problem}, choice: codexDefault, wantLabel: "codex · gpt-6.2-sol · medium", wantSaves: 1},
		{name: "a failed write keeps the adviser", store: &advisingStore{installed: []string{"claude", "codex"}, adviser: sonnetMedium}, choice: codexDefault, saveErr: errors.New("disk full"), wantErr: "disk full", wantLabel: sonnetMedium.Label(), wantSaves: 1},
		{name: "an AI not installed is refused unsaved", store: &advisingStore{installed: []string{"claude"}, adviser: sonnetMedium}, choice: codexDefault, wantErr: "codex is not installed", wantLabel: sonnetMedium.Label()},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			saves := 0
			tc.store.save = func(string, string, string) error { saves++; return tc.saveErr }
			err := tc.store.SwitchAdviser(tc.choice)
			if tc.wantErr == "" && err != nil || tc.wantErr != "" && (err == nil || err.Error() != tc.wantErr) {
				t.Fatalf("err = %v, want %q", err, tc.wantErr)
			}
			label, _ := tc.store.AdviserLabel()
			if label != tc.wantLabel || saves != tc.wantSaves {
				t.Fatalf("label %q after %d saves, want %q after %d", label, saves, tc.wantLabel, tc.wantSaves)
			}
			if current, installed := tc.store.AdviserSetup(); current.Label() != tc.wantLabel || !slices.Equal(installed, tc.store.installed) {
				t.Fatalf("setup = %+v, %v", current, installed)
			}
		})
	}
}
