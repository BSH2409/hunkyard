package tools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func switchesFile(t *testing.T, content string) string {
	t.Helper()
	path := File(t.TempDir())
	if content == "" {
		return path
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestEverythingIsOffWithoutAFile(t *testing.T) {
	switches, err := Read(switchesFile(t, ""))
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range Catalog {
		if switches.IsOn(Claude, tool.ID) {
			t.Errorf("%s is on", tool.ID)
		}
	}
}

func TestSwitchChangesOneToolOnOneHost(t *testing.T) {
	path := switchesFile(t, "")
	for _, change := range []struct {
		id string
		on bool
	}{{CopyButton, true}, {"guards", true}, {"guards", true}, {CopyButton, false}} {
		if err := Switch(path, Claude, change.id, change.on); err != nil {
			t.Fatal(err)
		}
	}
	switches, err := Read(path)
	if err != nil {
		t.Fatal(err)
	}
	if switches.IsOn(Claude, CopyButton) || !switches.IsOn(Claude, "guards") || switches.IsOn(Codex, "guards") {
		t.Fatalf("switches = %+v", switches)
	}
}

func TestSwitchKeepsToolsItDoesNotKnow(t *testing.T) {
	path := switchesFile(t, `{"format":1,"claude":{"from_a_later_release":true},"codex":{"undo":true}}`)
	if err := Switch(path, Claude, CopyButton, true); err != nil {
		t.Fatal(err)
	}
	switches, err := Read(path)
	if err != nil || !switches.IsOn(Claude, "from_a_later_release") || !switches.IsOn(Codex, "undo") {
		t.Fatalf("switches = %+v, %v", switches, err)
	}
}

func TestSwitchesAndTestCommandsKeepEachOther(t *testing.T) {
	path := switchesFile(t, "")
	for _, err := range []error{
		Switch(path, Claude, TurnTests, true),
		SetTestCommand(path, "shop-1", "make test"),
		SetTestCommand(path, "blog-2", "npm test"),
		Switch(path, Claude, CopyButton, true),
		SetTestCommand(path, "blog-2", ""),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	switches, err := Read(path)
	if err != nil || !switches.IsOn(Claude, TurnTests) || !switches.IsOn(Claude, CopyButton) ||
		len(switches.TestCommands) != 1 || switches.TestCommands["shop-1"] != "make test" {
		t.Fatalf("switches = %+v, %v", switches, err)
	}
}

func TestADamagedOrNewerFileTurnsEverythingOffAndIsLeftAlone(t *testing.T) {
	for content, reason := range map[string]string{
		`{"format":1,"claude":{"copy":tr`:       "not valid JSON",
		`{"format":2,"claude":{"copy":true}}`:   "newer Hunkyard",
		`{"claude":{"copy":true}}`:              "no format",
		`{"format":1,"claude":{"copy":"true"}}`: "not valid JSON",
	} {
		path := switchesFile(t, content)
		switches, err := Read(path)
		if err == nil || !strings.Contains(err.Error(), reason) || switches.IsOn(Claude, CopyButton) {
			t.Errorf("%s: switches %+v, err %v", content, switches, err)
		}
		if err := Switch(path, Claude, CopyButton, true); err == nil {
			t.Errorf("%s was overwritten", content)
		}
		if kept, _ := os.ReadFile(path); string(kept) != content {
			t.Errorf("%s became %s", content, kept)
		}
	}
}

func TestAToolKeepsItsSettingsUnderANewName(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tools.json")
	before := `{"format":1,"claude":{"grill-me":true,"undo":true},"codex":{"grill-me":true,"devils-advocate":false},"options":{"grill-me.words":"120","grill-me.long-requests":"off"}}`
	if err := os.WriteFile(path, []byte(before), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Switch(path, Claude, Undo, false); err != nil {
		t.Fatal(err)
	}
	switches, err := Read(path)
	if err != nil || !switches.IsOn(Claude, DevilsAdvocate) || switches.IsOn(Codex, DevilsAdvocate) || switches.IsOn(Claude, Undo) {
		t.Errorf("%+v, %v", switches, err)
	}
	if switches.Number(DevilsAdvocateWords) != 120 || switches.IsOptionOn(DevilsAdvocateLongRequests) {
		t.Errorf("options %v", switches.Options)
	}
	if after, err := os.ReadFile(path); err != nil || strings.Contains(string(after), "grill-me") {
		t.Errorf("%s, %v", after, err)
	}
}
