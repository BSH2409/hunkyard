package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BSH2409/hunkyard/internal/comment"
	"github.com/BSH2409/hunkyard/internal/preferences"
	"github.com/BSH2409/hunkyard/internal/telemetry"
)

// TestTelemetryNeverRecordsContent drives the hook, comment, list, pack and
// export paths with marker text and checks that none of it, nor a repository
// name, branch or path, reaches the telemetry folder or its export.
func TestTelemetryNeverRecordsContent(t *testing.T) {
	if !preferences.SupportedPlatform {
		t.Skip("preferences are unsupported on this platform")
	}
	root := filepath.Join(t.TempDir(), "marker-root")
	home := filepath.Join(root, "home")
	prefs := filepath.Join(home, ".agents")
	repo := filepath.Join(root, "acme-secret-repo")
	packDir := filepath.Join(root, "marker-pack-folder")
	for _, d := range []string{home, repo, filepath.Join(packDir, "reference")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("HUNKYARD_PREFERENCES_HOME", prefs)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	dir := telemetryOn(t)

	git := func(args ...string) {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", repo, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false"}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	git("init", "-q", "-b", "marker-branch")
	if err := os.WriteFile(filepath.Join(repo, "a.go"), []byte("package a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", "-A")
	git("commit", "-q", "-m", "init")
	git("remote", "add", "origin", "https://example.invalid/acme-secret-org/acme-secret-repo.git")
	t.Chdir(repo)

	if err := os.WriteFile(filepath.Join(packDir, "SKILL.md"), []byte("# marker-pack\n\n## References\n\n- [naming](reference/naming.md)\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(packDir, "reference", "naming.md"), []byte("- [marker-key] MARKER_PACKRULE name values by domain.\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	registry := []commandDescriptor{
		{name: "preferences", handler: func(args []string) { preferencesExit(t, args, "") }},
		{name: "comment", handler: func(args []string) {
			if err := comment.RunComment(args); err != nil {
				t.Errorf("comment: %v", err)
			}
		}},
		{name: "telemetry", handler: func(args []string) {
			if err := telemetryCommand(args, io.Discard); err != nil {
				t.Errorf("telemetry: %v", err)
			}
		}},
	}
	run := func(args ...string) {
		t.Helper()
		if _, err := dispatchWithRegistry(args, registry); err != nil {
			t.Fatal(err)
		}
	}

	preferencesExit(t, []string{"capture", "--explicit", "--directive", "MARKER_DIRECTIVE use domain names.", "--scope", "global", "--surface", "naming", "--json"}, "MARKER_PROMPT always use domain names")
	hook := func(event string, extra map[string]any) {
		t.Helper()
		payload := map[string]any{"hook_event_name": event, "session_id": "marker-session", "cwd": repo}
		for k, v := range extra {
			payload[k] = v
		}
		data, _ := json.Marshal(payload)
		preferencesExit(t, []string{"hook", "--event", event}, string(data))
	}
	hook("SessionStart", nil)
	hook("UserPromptSubmit", map[string]any{"prompt": "MARKER_PROMPT please rename the helper"})
	hook("PreToolUse", map[string]any{"tool_name": "Edit", "tool_input": map[string]any{"file_path": filepath.Join(repo, "a.go"), "new_string": "MARKER_PROMPT"}})
	run("comment", "--output", repo, "a.go:1", "MARKER_COMMENT body", "-marker-dash", "--author", "-MARKER_DASHVALUE")
	run("preferences", "list", "--json")
	run("preferences", "pack", "seal", packDir, "--name", "marker-pack", "--version", "1.0.0")
	run("preferences", "pack", "install", packDir, "--yes")
	exported := filepath.Join(root, "export.tar.gz")
	run("telemetry", "export", "--out", exported)

	events, _ := telemetryLines(t, dir)
	kinds := map[string]bool{}
	hookEvents := map[string]bool{}
	for _, ev := range events {
		kinds[ev["kind"].(string)] = true
		if ev["kind"] == "hook" {
			name, _ := ev["event"].(string)
			hookEvents[name] = true
		}
	}
	for _, want := range []string{"SessionStart", "UserPromptSubmit", "PreToolUse"} {
		if !hookEvents[want] {
			t.Errorf("no hook event for %s (got %v)", want, hookEvents)
		}
	}
	t.Logf("kinds: %v", kinds)
	for _, want := range []string{"command", "hook", "delivery", "pack"} {
		if !kinds[want] {
			t.Errorf("no %s event recorded", want)
		}
	}
	if len(events) == 0 {
		t.Fatal("telemetry recorded nothing")
	}

	var texts = map[string]string{}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasSuffix(e.Name(), ".gz") {
			data = []byte(gunzipBytes(t, data))
		}
		texts["file "+e.Name()] = string(data)
	}
	for name, body := range untarGz(t, exported) {
		texts["export "+name] = body
	}
	if len(texts) < 2 {
		t.Fatalf("nothing to check: %v", texts)
	}
	forbidden := []string{"acme-secret-repo", "acme-secret-org", "marker-branch", "MARKER_", "marker-dash", "marker-pack", "marker-key", "marker-session", root, home, repo, "marker-root"}
	for name, text := range texts {
		for _, bad := range forbidden {
			if strings.Contains(text, bad) {
				t.Errorf("%s contains %q", name, bad)
			}
		}
	}
	telemetry.ResetForTest()
}

// preferencesExit runs one preferences command in process and fails the test
// when it exits non-zero.
func preferencesExit(t *testing.T, args []string, stdin string) {
	t.Helper()
	var out, errOut bytes.Buffer
	if code := preferences.Run(args, strings.NewReader(stdin), &out, &errOut); code != 0 {
		t.Fatalf("preferences %v exited %d: %s %s", args, code, out.String(), errOut.String())
	}
}

func gunzipBytes(t *testing.T, data []byte) string {
	t.Helper()
	zr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	out, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func untarGz(t *testing.T, path string) map[string]string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	zr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(zr)
	out := map[string]string{}
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		text := string(body)
		if strings.HasSuffix(h.Name, ".gz") {
			text = gunzipBytes(t, body)
		}
		out[h.Name] = h.Name + "\n" + text
	}
}
