package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/BSH2409/hunkyard/internal/buildinfo"
	"github.com/BSH2409/hunkyard/internal/selfupdate"
	"github.com/BSH2409/hunkyard/internal/testutil"
)

func TestParseUpdateArgs(t *testing.T) {
	tests := []struct {
		args    []string
		want    selfupdate.UpdateOptions
		wantErr bool
	}{
		{nil, selfupdate.UpdateOptions{}, false},
		{[]string{"--check", "--json"}, selfupdate.UpdateOptions{CheckOnly: true, JSON: true}, false},
		{[]string{"--to", "v2.3.1", "--yes"}, selfupdate.UpdateOptions{ToVersion: "v2.3.1", AssumeYes: true}, false},
		{[]string{"--to=v2.3.1", "-y"}, selfupdate.UpdateOptions{ToVersion: "v2.3.1", AssumeYes: true}, false},
		{[]string{"--json"}, selfupdate.UpdateOptions{}, true},
		{[]string{"--to"}, selfupdate.UpdateOptions{}, true},
		{[]string{"v2.3.1"}, selfupdate.UpdateOptions{}, true},
	}
	for _, tt := range tests {
		got, err := parseUpdateArgs(tt.args)
		if (err != nil) != tt.wantErr || (!tt.wantErr && got != tt.want) {
			t.Errorf("parseUpdateArgs(%v) = %+v, %v", tt.args, got, err)
		}
	}
}

func TestReleaseInfoJSON(t *testing.T) {
	previous := buildinfo.Version
	buildinfo.Version = "v2.1.0"
	t.Cleanup(func() { buildinfo.Version = previous })
	var out bytes.Buffer
	if err := writeReleaseInfo(&out); err != nil {
		t.Fatal(err)
	}
	want := `{"version":"v2.1.0","store_format":3,"reads_store_formats":[1,2,3],"notes_url":"https://github.com/BSH2409/hunkyard/releases/tag/v2.1.0"}`
	if strings.TrimSpace(out.String()) != want {
		t.Fatalf("release info = %s", out.String())
	}
	var manifest selfupdate.ReleaseManifest
	if err := json.Unmarshal(out.Bytes(), &manifest); err != nil {
		t.Fatal(err)
	}
}

func TestFinishUpdateRefreshesStaleGlobalIntegrations(t *testing.T) {
	isolateAgentPATH(t)
	home := t.TempDir()
	testutil.SetHome(t, home)
	t.Setenv("HUNKYARD_PREFERENCES_HOME", filepath.Join(home, ".agents"))
	t.Chdir(t.TempDir())
	skill := filepath.Join(home, ".claude", "skills", "hunkyard", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(skill), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(skill, []byte("old content"), 0o644); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := finishUpdate("v2.0.0", &out); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(skill); string(data) == "old content" {
		t.Fatal("stale skill not refreshed")
	}
	text := out.String()
	for _, want := range []string{"Updated Hunkyard v2.0.0 → " + buildinfo.Version, "Refreshed integrations: claude-code"} {
		if !strings.Contains(text, want) {
			t.Errorf("summary lacks %q:\n%s", want, text)
		}
	}
	if _, err := os.Stat(filepath.Join(home, ".codex")); !os.IsNotExist(err) {
		t.Fatal("installed an integration the user had not set up")
	}
}

func TestFinishUpdateWithNothingInstalled(t *testing.T) {
	isolateAgentPATH(t)
	home := t.TempDir()
	testutil.SetHome(t, home)
	t.Setenv("HUNKYARD_PREFERENCES_HOME", filepath.Join(home, ".agents"))
	var out bytes.Buffer
	if err := finishUpdate("v2.0.0", &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Integrations already current") {
		t.Fatalf("summary:\n%s", out.String())
	}
	if entries, _ := os.ReadDir(home); len(entries) != 0 {
		t.Fatalf("finishUpdate wrote into an empty home: %v", entries)
	}
}

func TestNoticeCommand(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{nil, "review"},
		{[]string{"status", "--json"}, "status"},
		{[]string{"--version"}, "--version"},
		{[]string{"-v"}, "--version"},
		{[]string{"preferences", "yard"}, "preferences yard"},
		{[]string{"preferences", "hook", "--event", "Stop"}, "preferences"},
		{[]string{"plan.md"}, "review"},
		{[]string{"--no-open"}, "review"},
		{[]string{"help"}, "help"},
		{[]string{"--help"}, "help"},
		{[]string{"feedback", "await"}, "feedback"},
		{[]string{"_serve"}, "_serve"},
	} {
		if got := noticeCommand(tc.args); got != tc.want {
			t.Errorf("noticeCommand(%v) = %q, want %q", tc.args, got, tc.want)
		}
	}
}

func TestBeforeCommandKeepsPreviousBinaryOnUnix(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows removes it on a later run")
	}
	t.Setenv("HUNKYARD_NO_UPDATE_CHECK", "1")
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	previous := executable + ".old"
	if err := os.WriteFile(previous, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(previous) })
	beforeCommand([]string{"status"})
	if _, err := os.Stat(previous); err != nil {
		t.Fatalf("hunkyard.old removed by an ordinary command: %v", err)
	}
}

func TestFinishUpdateSurvivesIntegrationWriteError(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("needs a directory the test process cannot write to")
	}
	isolateAgentPATH(t)
	home := t.TempDir()
	testutil.SetHome(t, home)
	t.Setenv("HUNKYARD_PREFERENCES_HOME", filepath.Join(home, ".agents"))
	skill := filepath.Join(home, ".claude", "skills", "hunkyard", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(skill), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(skill, []byte("old content"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Dir(skill), 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(filepath.Dir(skill), 0o755) })
	var out bytes.Buffer
	if err := finishUpdate("v2.0.0", &out); err != nil {
		t.Fatalf("finishUpdate failed on an integration error: %v", err)
	}
	if !strings.Contains(out.String(), "Could not refresh integrations") {
		t.Fatalf("summary:\n%s", out.String())
	}
}

func TestFinishUpdateLeavesSymlinkedSkillsAlone(t *testing.T) {
	isolateAgentPATH(t)
	home := t.TempDir()
	testutil.SetHome(t, home)
	t.Setenv("HUNKYARD_PREFERENCES_HOME", filepath.Join(home, ".agents"))
	skills := filepath.Join(home, ".claude", "skills")
	if err := os.MkdirAll(filepath.Join(skills, "hunkyard"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skills, "hunkyard", "SKILL.md"), []byte("old content"), 0o644); err != nil {
		t.Fatal(err)
	}
	linked := t.TempDir()
	if err := os.WriteFile(filepath.Join(linked, "SKILL.md"), []byte("my checkout"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(linked, filepath.Join(skills, "hunkyard-cli")); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := finishUpdate("v2.0.0", &out); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Lstat(filepath.Join(skills, "hunkyard-cli")); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("symlinked skill replaced: %v", err)
	}
	if !strings.Contains(out.String(), "hunkyard install claude-code --force") {
		t.Fatalf("summary lacks the manual refresh hint:\n%s", out.String())
	}
}
