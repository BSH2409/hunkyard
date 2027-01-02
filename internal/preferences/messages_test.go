package preferences

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BSH2409/hunkyard/internal/testutil"
	"github.com/BSH2409/hunkyard/internal/tools"
)

func TestPickMessageDeterministic(t *testing.T) {
	first := pickMessage(spinnerVerbs, "s1:t1")
	if again := pickMessage(spinnerVerbs, "s1:t1"); again != first {
		t.Fatal("same seed picked different messages")
	}
	seen := map[string]bool{}
	for _, seed := range []string{"a", "b", "c", "d", "e", "f", "g", "h"} {
		seen[pickMessage(rulesLoaded.lines, seed)] = true
	}
	if len(seen) < 2 {
		t.Fatal("pool never varies")
	}
}

func claudeSettings(t *testing.T, s *Store, initial string) map[string]any {
	t.Helper()
	dir := filepath.Join(s.config.Root, "claude")
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	if initial != "" {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(initial), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		if _, err := s.installHook("claude"); err != nil {
			t.Fatal(err)
		}
	}
	return readJSONFile(filepath.Join(dir, "settings.json"))
}

func TestInstallMergesSpinnerSettingsWithoutClobbering(t *testing.T) {
	s := testStore(t)
	settings := claudeSettings(t, s, `{"spinnerVerbs":{"mode":"append","verbs":["Thinking"]}}`)
	verbs := stringValues(record(settings["spinnerVerbs"])["verbs"])
	if verbs[0] != "Thinking" || len(verbs) != 1+len(spinnerVerbs) {
		t.Fatalf("verbs clobbered or duplicated: %v", verbs)
	}
	tips := stringValues(record(settings["spinnerTipsOverride"])["tips"])
	if len(tips) != len(spinnerTips) {
		t.Fatalf("tips: %v", tips)
	}
}

func TestInstallKeepsExistingStatusLine(t *testing.T) {
	s := testStore(t)
	settings := claudeSettings(t, s, `{"statusLine":{"type":"command","command":"mine"}}`)
	if record(settings["statusLine"])["command"] != "mine" {
		t.Fatalf("status line replaced: %v", settings["statusLine"])
	}
	for name, before := range map[string]string{
		"none":    "",
		"earlier": `{"statusLine":{"type":"command","command":"'/usr/bin/hunkyard' preferences statusline --root '/home/x/.agents'"}}`,
	} {
		line := record(claudeSettings(t, testStore(t), before)["statusLine"])
		if !strings.Contains(textField(line["command"]), "preferences statusline --events --root") || fmt.Sprint(line["refreshInterval"]) != "1" {
			t.Fatalf("%s: status line = %v", name, line)
		}
	}
	wrapped := `echo mine; '/usr/bin/hunkyard' preferences statusline --root '/home/x/.agents'`
	document := map[string]any{"statusLine": map[string]any{"command": wrapped}}
	mergeClaudeSpinnerSettings(document, "ours")
	if record(document["statusLine"])["command"] != wrapped {
		t.Fatalf("the user's own line was replaced: %v", document["statusLine"])
	}
}

func TestCodexInstallAddsNoSpinnerSettings(t *testing.T) {
	s := testStore(t)
	result, err := s.installHook("codex")
	if err != nil {
		t.Fatal(err)
	}
	settings := readJSONFile(textField(result["path"]))
	if settings["spinnerVerbs"] != nil || settings["statusLine"] != nil {
		t.Fatal("codex config got Claude-only settings")
	}
}

func TestStatuslineOutput(t *testing.T) {
	testutil.SetHome(t, t.TempDir())
	s := storeWithPending(t)
	captureRule(t, s, "Prefer clear names.", "naming")
	var out bytes.Buffer
	if exit := Run([]string{"statusline", "--root", s.config.Root}, strings.NewReader(""), &out, &bytes.Buffer{}); exit != 0 {
		t.Fatalf("exit %d", exit)
	}
	line := strings.TrimSpace(out.String())
	if !strings.HasPrefix(line, "◆ Hunkyard: ") || !strings.Contains(line, "1 pending") || len([]rune(line)) > 80 {
		t.Fatalf("status line %q", line)
	}
}

func TestTheStatusLineHasTheItemsOfTheUserAroundHunkyards(t *testing.T) {
	home := t.TempDir()
	testutil.SetHome(t, home)
	t.Setenv("COLUMNS", "")
	s := storeWithPending(t)
	file := tools.File(home)
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	line := func(options string) string {
		t.Helper()
		if err := os.WriteFile(file, []byte(`{"format":1,"options":`+options+`}`), 0o600); err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		runStatusline([]string{"--root", s.config.Root}, strings.NewReader(`{"model":{"display_name":"Opus"},"context_window":{"used_percentage":42}}`), &out)
		return strings.NewReplacer("\x1b[2m", "", "\x1b[22;39m", "").Replace(strings.TrimSuffix(out.String(), "\n"))
	}
	if got := line(`{"statusline.items":"model, hunkyard, second-line, context","statusline.hunkyard":"short"}`); got != "Opus │ ◆ Hunkyard: 0 rules · 1 pending\ncontext 42%" {
		t.Errorf("%q", got)
	}
	if got := line(`{"statusline.items":"no such item"}`); !strings.HasPrefix(got, "◆ Hunkyard: 0 rules · 1 pending · maint ") {
		t.Errorf("with unusable items: %q", got)
	}
}
