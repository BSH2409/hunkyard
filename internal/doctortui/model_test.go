package doctortui

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/termui"
)

var (
	skillFix = &Fix{Action: "Install the skill", Changes: []string{"~/.claude/skills/hunkyard"}}
	hooksFix = &Fix{Action: "Install the hooks", Changes: []string{"~/.a-long-profile-folder-name/another-long-folder/settings.json (your other hooks stay)"}}
)

// fakeSetup is a setup whose fixes work unless failing names them.
type fakeSetup struct {
	failing     map[string]string
	hangs       chan struct{} // when set, a fix waits for it
	settings    []config.SettingValue
	settingsErr error
	saveErr     error
	offer       string
	fixed       []string
	saved       []string
}

func (f *fakeSetup) Checks() Report {
	skill := Check{ID: "claude_skill", Agent: "Claude Code", Title: "Skill", State: Working, Detail: "Installed and up to date."}
	hooks := Check{ID: "claude_hooks", Agent: "Claude Code", Title: "Preference hooks", State: Working, Detail: "Installed."}
	if !slices.Contains(f.fixed, skill.ID) {
		skill.State, skill.Detail, skill.Fix = Broken, "Not installed.", skillFix
	}
	if !slices.Contains(f.fixed, hooks.ID) {
		hooks.State, hooks.Detail, hooks.Fix = Broken, "Missing or stale.", hooksFix
	}
	return Report{
		Checks: []Check{
			{ID: "config", Title: "Config file", State: Working, Detail: "~/.hunkyard.config.json is valid."},
			skill, hooks,
			{ID: "claude_statusline", Agent: "Claude Code", Title: "Animated status line", State: NotAdded, Detail: "Optional."},
			{ID: "maintenance", Title: "Maintenance", State: Reminder, Detail: "Off.", Setting: "preferences_maintenance.host"},
		},
		AbsentAgents: []string{"Codex"},
	}
}

func (f *fakeSetup) Fix(id string) error {
	if f.hangs != nil {
		<-f.hangs
	}
	if problem := f.failing[id]; problem != "" {
		return errors.New(problem)
	}
	f.fixed = append(f.fixed, id)
	return nil
}

func (f *fakeSetup) Settings() ([]config.SettingValue, error) { return f.settings, f.settingsErr }

func (f *fakeSetup) Save(key, text string) (string, error) {
	if f.saveErr != nil {
		return "", f.saveErr
	}
	f.saved = append(f.saved, key+"="+text)
	return f.offer, nil
}

func (f *fakeSetup) Reset(key string) error {
	f.saved = append(f.saved, key+" reset")
	return nil
}

// defaultSettings is every setting at its default, in an empty home.
func defaultSettings(t *testing.T) []config.SettingValue {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	settings, err := config.ReadSettings(home)
	if err != nil {
		t.Fatal(err)
	}
	return settings
}

func checkedModel(t *testing.T, setup *fakeSetup) Model {
	t.Helper()
	return Model{}.SettingsRead(setup.Settings()).Checked(setup.Checks())
}

// press sends keys by name; a name of one rune is that rune.
func press(m Model, names ...string) (Model, *Effect) {
	var effect *Effect
	for _, name := range names {
		m, effect = m.Update(termui.KeyNamed(name))
	}
	return m, effect
}

var styles = regexp.MustCompile("\033\\[[0-9;?]*[A-Za-z]")

// screenText is what the screen says, without its styles.
func screenText(m Model, width, height int) string {
	return styles.ReplaceAllString(strings.Join(m.View(width, height), "\n"), "")
}

func TestEveryScreenFitsTheTerminal(t *testing.T) {
	setup := &fakeSetup{settings: defaultSettings(t), failing: map[string]string{}}
	base := checkedModel(t, setup)
	base.failures = map[string]string{"claude_hooks": "could not write " + strings.Repeat("/a-long-folder", 12)}
	screens := map[string][]string{
		"health": {"1"}, "agents": {"2"}, "reviews": {"3"}, "advanced": {"3", "end", "enter", "end"}, "preferences": {"4"}, "privacy": {"5"},
		"help": {"?"}, "fix": {"enter"}, "fix all": {"F"}, "choice": {"3", "j", "enter"}, "editor": {"3", "j", "j", "enter", "7"},
	}
	for name, keys := range screens {
		for _, size := range [][2]int{{200, 50}, {120, 30}, {100, 24}, {80, 24}, {60, 20}, {40, 12}, {20, 4}, {3, 2}, {1, 1}} {
			t.Run(fmt.Sprintf("%s %dx%d", name, size[0], size[1]), func(t *testing.T) {
				m, _ := press(base, keys...)
				lines := strings.Split(screenText(m, size[0], size[1]), "\n")
				if len(lines) != size[1] {
					t.Errorf("%d lines, want %d", len(lines), size[1])
				}
				for _, line := range lines {
					if termui.TextWidth(line) > size[0] {
						t.Errorf("line is %d cells wide: %q", termui.TextWidth(line), line)
					}
				}
			})
		}
	}
}

func TestScreensShowWhatMatters(t *testing.T) {
	setup := &fakeSetup{settings: defaultSettings(t)}
	base := checkedModel(t, setup)
	for _, test := range []struct {
		name string
		keys []string
		want []string
	}{
		{"problems first", nil, []string{"Health 2", "Needs attention · 2", "✗ Claude Code · Skill", "• Maintenance", "✓ Config file", "enter install the skill", "F fix all"}},
		{"agents", []string{"2"}, []string{"── Claude Code", "· Animated status line", "not added", "Codex · not on this machine"}},
		{"a fix says what it changes", []string{"j", "enter"}, []string{"Install the hooks?", "changes", "settings.json", "Yes"}},
		{"a setting", []string{"3", "j", "j"}, []string{"Port", "5000", "default"}},
		{"a warning before the choice", []string{"3", "j", "enter"}, []string{"has no login", "127.0.0.1", "this computer only", "Other…"}},
		{"a zero in words", []string{"4", "end", "k"}, []string{"Restate prompts from", "off"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			m, _ := press(base, test.keys...)
			text := screenText(m, 120, 30)
			for _, want := range test.want {
				if !strings.Contains(text, want) {
					t.Errorf("no %q in\n%s", want, text)
				}
			}
		})
	}
}

func TestKeysAskForEffects(t *testing.T) {
	setup := &fakeSetup{settings: defaultSettings(t)}
	base := checkedModel(t, setup)
	for _, test := range []struct {
		name string
		keys []string
		want string
	}{
		{"fix", []string{"enter", "enter"}, "fix claude_skill"},
		{"fix all", []string{"F", "y"}, "fix claude_skill claude_hooks"},
		{"no", []string{"enter", "n"}, ""},
		{"no by arrow", []string{"enter", "down", "enter"}, ""},
		{"switch", []string{"3", "enter"}, "save no_open=off"},
		{"choice", []string{"3", "j", "enter", "home", "enter"}, "save host=127.0.0.1"},
		{"other choice", []string{"3", "j", "enter", "end", "enter", "1", "enter"}, "save host=1"},
		{"number", []string{"3", "j", "j", "enter", "7", "0", "enter"}, "save port=70"},
		{"nothing typed", []string{"3", "j", "j", "enter", "enter"}, ""},
		{"nothing to reset", []string{"3", "u"}, ""},
		{"check again", []string{"r"}, "check"},
		{"quit", []string{"q"}, "quit"},
		{"leave from a form", []string{"3", "j", "j", "enter", "ctrl+c"}, "leave"},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, effect := press(base, test.keys...)
			got := ""
			if effect != nil {
				ids := []string{""}
				for _, check := range effect.Fixes {
					ids = append(ids, check.ID)
				}
				got = map[effectKind]string{effectQuit: "quit", effectLeave: "leave", effectCheck: "check", effectFix: "fix" + strings.Join(ids, " "), effectSave: "save " + effect.Key + "=" + effect.Text, effectReset: "reset " + effect.Key}[effect.Kind]
			}
			if got != test.want {
				t.Errorf("effect %q, want %q", got, test.want)
			}
		})
	}
}

func TestACheckLeadsToItsSetting(t *testing.T) {
	m, _ := press(checkedModel(t, &fakeSetup{settings: defaultSettings(t)}), "j", "j", "enter")
	if r, _ := m.selected(); m.tab != tabPreferences || r.id() != "setting preferences_maintenance.host" {
		t.Errorf("on tab %d, row %q", m.tab, r.id())
	}
}

func TestARefusedValueStaysInTheEditor(t *testing.T) {
	m, _ := press(checkedModel(t, &fakeSetup{settings: defaultSettings(t)}), "3", "j", "j", "enter", "0")
	m = m.Saved("port", "", errors.New("type a whole number from 1 to 65535"))
	if text := screenText(m, 80, 24); !strings.Contains(text, "value: 0") || !strings.Contains(text, "from 1 to 65535") {
		t.Errorf("the refusal or the text is gone:\n%s", text)
	}
}

func TestAnUnusableSettingIsMarkedAndCanBeReset(t *testing.T) {
	settings := defaultSettings(t)
	port := slices.IndexFunc(settings, func(s config.SettingValue) bool { return s.Key == "port" })
	settings[port].Problem, settings[port].IsSet = "it is not a number", true
	m, _ := press(checkedModel(t, &fakeSetup{settings: settings}), "3", "j", "j")
	if text := screenText(m, 120, 30); !strings.Contains(text, "not usable") || !strings.Contains(text, "it is not a number") || !strings.Contains(text, "u default") {
		t.Errorf("the problem is not shown:\n%s", text)
	}
	if _, effect := press(m, "u"); effect == nil || effect.Kind != effectReset || effect.Key != "port" {
		t.Errorf("u asks for %+v", effect)
	}
}

func TestAnUnreadableConfigShowsItsErrorOnEverySettingsTab(t *testing.T) {
	setup := &fakeSetup{settingsErr: errors.New("~/.hunkyard.config.json line 3: unexpected }")}
	for _, key := range []string{"3", "4", "5"} {
		m, _ := press(checkedModel(t, setup), key)
		if text := screenText(m, 80, 24); !strings.Contains(text, "line 3: unexpected }") {
			t.Errorf("tab %s does not name the error:\n%s", key, text)
		}
		if _, effect := press(m, "enter"); effect != nil {
			t.Errorf("enter on tab %s asks for %+v", key, effect)
		}
	}
}

func TestClicksDoWhatTheKeysDo(t *testing.T) {
	m := checkedModel(t, &fakeSetup{settings: defaultSettings(t)})
	at := func(m Model, text string) (x, y int) {
		for y, line := range strings.Split(screenText(m, 120, 30), "\n") {
			if before, _, ok := strings.Cut(line, text); ok {
				return termui.TextWidth(before), y
			}
		}
		t.Fatalf("no %q on screen", text)
		return 0, 0
	}
	click := func(m Model, text string) (Model, *Effect) {
		x, y := at(m, text)
		return m.Clicked(x, y, 120, 30)
	}
	m, _ = click(m, "✗ Claude Code · Preference hooks")
	if m.cursors[tabHealth] != 1 {
		t.Fatalf("cursor on %d after a click on the second row", m.cursors[tabHealth])
	}
	m, _ = click(m, "✗ Claude Code · Preference hooks")
	if m.form.kind != formFix {
		t.Fatal("a second click does not open the fix")
	}
	if _, effect := click(m, "Yes"); effect == nil || effect.Kind != effectFix {
		t.Errorf("a click on Yes asks for %+v", effect)
	}
	if moved, _ := click(checkedModel(t, &fakeSetup{}), "Privacy"); moved.tab != tabPrivacy {
		t.Errorf("a click on a tab opens tab %d", moved.tab)
	}
}

// drive shows the doctor and presses each key once the text before it is on
// screen, given as pairs of text and key. It ends with ctrl+c.
func drive(t *testing.T, setup Setup, steps ...string) string {
	t.Helper()
	keys := make(chan termui.Key, 1)
	screen := &recorder{keys: keys, steps: steps}
	hasLeft, err := Show(&termui.Screen{Keys: keys, Size: func() (int, int) { return 100, 30 }, Out: screen}, setup, false)
	if err != nil || !hasLeft || len(screen.steps) > 0 {
		t.Fatalf("left %v, error %v, steps not reached %q; last frame:\n%s", hasLeft, err, screen.steps, screen.last)
	}
	return screen.last
}

type recorder struct {
	keys  chan termui.Key
	steps []string
	last  string
}

func (r *recorder) Write(frame []byte) (int, error) {
	r.last = styles.ReplaceAllString(string(frame), "")
	if len(r.steps) >= 2 && strings.Contains(r.last, r.steps[0]) {
		r.keys <- termui.KeyNamed(r.steps[1])
		r.steps = r.steps[2:]
	}
	return len(frame), nil
}

func TestFixesRunAndTheChecksRunAgain(t *testing.T) {
	setup := &fakeSetup{settings: defaultSettings(t)}
	drive(t, setup, "Needs attention · 2", "F", "Fix 2 things?", "y", "Working · 3", "ctrl+c")
	if want := []string{"claude_skill", "claude_hooks"}; !slices.Equal(setup.fixed, want) {
		t.Errorf("fixed %q, want %q", setup.fixed, want)
	}
}

func TestAFailedFixKeepsItsReason(t *testing.T) {
	setup := &fakeSetup{settings: defaultSettings(t), failing: map[string]string{"claude_skill": "permission denied"}}
	last := drive(t, setup, "Needs attention · 2", "F", "Fix 2 things?", "y", "Needs attention · 1", "ctrl+c")
	for _, want := range []string{"the fix failed", "permission denied", "1 of 2 did not work"} {
		if !strings.Contains(last, want) {
			t.Errorf("no %q in\n%s", want, last)
		}
	}
}

func TestAFixThatNeverEndsLeavesTheScreenUsable(t *testing.T) {
	hangs := make(chan struct{})
	t.Cleanup(func() { close(hangs) })
	setup := &fakeSetup{settings: defaultSettings(t), hangs: hangs}
	drive(t, setup, "Needs attention · 2", "enter", "Install the skill?", "y", "Install the skill…", "q", "is still running", "3", "Open the browser", "ctrl+c")
}

func TestASavedSettingOffersTheFixItCallsFor(t *testing.T) {
	setup := &fakeSetup{settings: defaultSettings(t), offer: "claude_hooks"}
	drive(t, setup, "Needs attention · 2", "3", "Open the browser", "enter", "Install the hooks?", "ctrl+c")
	if want := []string{"no_open=off"}; !slices.Equal(setup.saved, want) {
		t.Errorf("saved %q, want %q", setup.saved, want)
	}
}
