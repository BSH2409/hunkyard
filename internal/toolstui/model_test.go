package toolstui

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/BSH2409/hunkyard/internal/termui"
	"github.com/BSH2409/hunkyard/internal/tools"
)

var rows = []Row{
	{ID: "copy", Name: "Copy button", IsOptional: true, Claude: HostState{State: On}, Codex: HostState{State: BuiltIn, Detail: "/copy"}},
	{ID: "guards", Name: "Guards", IsOptional: true, Claude: HostState{State: Off, Detail: "The plugin is not enabled"}, Codex: HostState{State: BuiltIn, Detail: "hunkyard yard"}},
	{ID: "undo", Name: "Undo", IsOptional: true, IsOptionalInCodex: true, Claude: HostState{State: Off}, Codex: HostState{State: NeedsApproval, Detail: "Open /hooks"}},
	{ID: "statusline", Name: "Status line", Claude: HostState{State: AlwaysOn}, Codex: HostState{State: NotAvailable}},
}

func press(m Model, names ...string) (Model, *effect) {
	var asked *effect
	for _, name := range names {
		m, asked = m.update(termui.KeyNamed(name))
	}
	return m, asked
}

var styles = regexp.MustCompile("\033\\[[0-9;?]*[A-Za-z]")

func screenText(m Model, width, height int) string {
	return styles.ReplaceAllString(strings.Join(m.frame(width, height).Rendered(true), "\n"), "")
}

func TestEveryScreenFitsTheTerminal(t *testing.T) {
	loaded := Model{host: tools.Claude}.loaded(rows, nil)
	busy := loaded
	busy.busy = "guards"
	screens := map[string]Model{
		"empty": {}, "list": loaded, "busy": busy,
		"failure": loaded.loaded(rows, errors.New("claude plugin install failed: "+strings.Repeat("a long reason ", 30))),
	}
	for name, m := range screens {
		for _, size := range [][2]int{{200, 50}, {80, 24}, {60, 20}, {40, 12}, {20, 4}, {3, 2}, {1, 1}} {
			lines := strings.Split(screenText(m, size[0], size[1]), "\n")
			if len(lines) != size[1] {
				t.Errorf("%s %v: %d lines", name, size, len(lines))
			}
			for _, line := range lines {
				if termui.TextWidth(line) > size[0] {
					t.Errorf("%s %v: %d cells in %q", name, size, termui.TextWidth(line), line)
				}
			}
		}
	}
}

func TestTheListShowsBothHosts(t *testing.T) {
	text := screenText(Model{host: tools.Claude}.loaded(rows, nil), 80, 24)
	for _, want := range []string{"Claude Code", "Codex", "Copy button", "on", "/copy", "always on", "not available"} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in\n%s", want, text)
		}
	}
	if blocked, _ := press(Model{host: tools.Claude}.loaded(rows, nil), "j"); !strings.Contains(screenText(blocked, 80, 24), "The plugin is not enabled") {
		t.Error("the reason the selected tool is off is missing")
	}
}

func TestKeysAskForEffects(t *testing.T) {
	loaded := Model{host: tools.Claude}.loaded(rows, nil)
	for _, test := range []struct {
		keys []string
		want string
	}{
		{[]string{"enter"}, "switch claude copy false"},
		{[]string{"j", " "}, "switch claude guards true"},
		{[]string{"j", "j", "j", "enter"}, ""},
		{[]string{"tab", "enter"}, ""},
		{[]string{"tab", "j", "j", "enter"}, "switch codex undo false"},
		{[]string{"tab", "tab", "j", "j", "enter"}, "switch claude undo true"},
		{[]string{"q"}, "quit"},
		{[]string{"ctrl+c"}, "quit"},
	} {
		_, asked := press(loaded, test.keys...)
		got := ""
		if asked != nil {
			got = asked.kind
			if asked.kind == effectSwitch {
				got = fmt.Sprintf("%s %s %s %v", asked.kind, asked.host, asked.id, asked.on)
			}
		}
		if got != test.want {
			t.Errorf("%q asked for %q, want %q", test.keys, got, test.want)
		}
	}
}

func TestKeysWaitWhileClaudeRuns(t *testing.T) {
	m, _ := press(Model{host: tools.Claude}.loaded(rows, nil), "enter")
	if m.busy != "copy" {
		t.Fatalf("busy = %q", m.busy)
	}
	if _, asked := press(m, "enter"); asked != nil {
		t.Errorf("enter started %+v", asked)
	}
	if _, asked := press(m, "q"); asked == nil {
		t.Error("cannot quit")
	}
}

func TestAClickSwitchesTheToolUnderIt(t *testing.T) {
	m := Model{host: tools.Claude}.loaded(rows, nil)
	for y, line := range strings.Split(screenText(m, 80, 24), "\n") {
		if strings.Contains(line, "Guards") {
			if _, asked := m.clicked(4, y, 80, 24); asked == nil || asked.id != "guards" || !asked.on {
				t.Fatalf("asked %+v", asked)
			}
			if clicked, asked := m.clicked(nameWidth+claudeWidth+1, y+1, 80, 24); asked == nil || asked.host != tools.Codex || asked.id != "undo" || clicked.host != tools.Codex {
				t.Fatalf("in the Codex column: asked %+v", asked)
			}
			return
		}
	}
	t.Fatal("no row")
}

func TestTheColumnBeingSwitchedStaysOnANarrowScreen(t *testing.T) {
	m, _ := press(Model{host: tools.Claude}.loaded(rows, nil), "j", "j")
	if text := screenText(m, 50, 24); strings.Contains(text, "Codex") {
		t.Errorf("Codex in\n%s", text)
	}
	m, _ = press(m, "tab")
	text := screenText(m, 50, 24)
	for _, want := range []string{"Codex", "needs approval", "Open /hooks"} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in\n%s", want, text)
		}
	}
}

func pasted(m Model, text string) Model {
	for _, r := range text {
		m, _ = m.handled(termui.Key{Rune: r, Pasted: true}, 80, 24)
	}
	return m
}

func TestNotifyAsksForItsWebhookFirst(t *testing.T) {
	notify := []Row{{ID: tools.Notify, Name: "Notify", IsOptional: true, NeedsWebhook: true, Claude: HostState{State: Off}, Codex: HostState{State: NotAvailable}}}
	m, asked := press(Model{host: tools.Claude}.loaded(notify, nil), "enter")
	if asked != nil {
		t.Fatalf("switched on without a webhook: %+v", asked)
	}
	for _, want := range []string{"Apps & integrations", "Copy link", "Webhook URL"} {
		if text := screenText(m, 80, 24); !strings.Contains(text, want) {
			t.Errorf("no %q in\n%s", want, text)
		}
	}
	m = pasted(m, "https://example.com/q ")
	m, asked = press(m, "enter")
	if asked == nil || asked.kind != effectWebhook || asked.address != "https://example.com/q" {
		t.Fatalf("asked %+v", asked)
	}
	refused := m.loaded(notify, errors.New("example.com refused the message")).applied(*asked, errors.New("refused"))
	if text := screenText(refused, 80, 24); !strings.Contains(text, "https://example.com/q") || !strings.Contains(text, "refused the message") {
		t.Errorf("after a refusal:\n%s", text)
	}
	for _, size := range [][2]int{{80, 24}, {40, 12}, {20, 4}, {3, 2}, {1, 1}} {
		if lines := strings.Split(screenText(refused, size[0], size[1]), "\n"); len(lines) != size[1] {
			t.Errorf("%v: %d lines", size, len(lines))
		}
	}
	if cancelled, _ := press(refused, "esc"); strings.Contains(screenText(cancelled, 80, 24), "Webhook URL") {
		t.Error("esc kept the form open")
	}
	notify[0].NeedsWebhook, notify[0].Claude.State = false, On
	saved := m.loaded(notify, nil).applied(*asked, nil)
	if text := screenText(saved, 80, 24); strings.Contains(text, "Webhook URL") || !strings.Contains(text, "Sent a test message") {
		t.Errorf("after saving:\n%s", text)
	}
	if _, asked := press(saved, "enter"); asked == nil || asked.kind != effectSwitch || asked.on {
		t.Errorf("enter asked for %+v", asked)
	}
	if changing, _ := press(saved, "w"); !strings.Contains(screenText(changing, 80, 24), "Webhook URL") {
		t.Error("w does not change the webhook")
	}
}
