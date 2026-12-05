package main

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/BSH2409/hunkyard/internal/clicmd"
	"github.com/BSH2409/hunkyard/internal/telemetry"
)

func telemetryOn(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HUNKYARD_TELEMETRY", "1")
	t.Setenv("HUNKYARD_TELEMETRY_DIR", dir)
	telemetry.ResetForTest()
	commandRun.active = false
	t.Cleanup(func() {
		telemetry.ResetForTest()
		commandRun.active = false
	})
	return dir
}

func telemetryLines(t *testing.T, dir string) (events []map[string]any, raw string) {
	var all strings.Builder
	defer func() { raw = all.String() }()
	t.Helper()
	files, _ := filepath.Glob(filepath.Join(dir, "events-*.jsonl"))
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		all.Write(data)
		for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
			if line == "" {
				continue
			}
			var ev map[string]any
			if err := json.Unmarshal([]byte(line), &ev); err != nil {
				t.Fatal(err)
			}
			events = append(events, ev)
		}
	}
	return events, raw
}

func stubRegistry(names ...string) []commandDescriptor {
	var reg []commandDescriptor
	for _, n := range names {
		reg = append(reg, commandDescriptor{name: n, handler: func([]string) {}, help: "x"})
	}
	return reg
}

func TestCommandEventStartEnd(t *testing.T) {
	dir := telemetryOn(t)
	if _, err := dispatchWithRegistry([]string{"preferences", "list", "--json"}, stubRegistry("preferences")); err != nil {
		t.Fatal(err)
	}
	events, _ := telemetryLines(t, dir)
	if len(events) != 2 {
		t.Fatalf("events = %v", events)
	}
	start, end := events[0], events[1]
	if start["kind"] != "command" || start["phase"] != "start" || start["name"] != "preferences list" ||
		!reflect.DeepEqual(start["flags"], []any{"json"}) {
		t.Fatalf("start = %v", start)
	}
	if end["phase"] != "end" || end["name"] != "preferences list" || end["exit"] != float64(0) {
		t.Fatalf("end = %v", end)
	}
	if _, ok := end["duration_ms"]; !ok {
		t.Fatalf("end has no duration_ms: %v", end)
	}
}

func TestBlockingCommandStartOnly(t *testing.T) {
	for _, tc := range []struct {
		command string
		args    []string
	}{
		{"review", nil}, {"plan", nil}, {"resume", nil}, {"plan-hook", []string{"--mode", "claude"}}, {"feedback", []string{"await", "--session", "x"}},
		{"_serve", nil}, {"live", nil}, {"preview", nil},
	} {
		t.Run(tc.command, func(t *testing.T) {
			dir := telemetryOn(t)
			if _, err := dispatchWithRegistry(append([]string{tc.command}, tc.args...), stubRegistry(tc.command)); err != nil {
				t.Fatal(err)
			}
			events, _ := telemetryLines(t, dir)
			if len(events) != 1 || events[0]["phase"] != "start" {
				t.Fatalf("events = %v", events)
			}
		})
	}
}

func TestFlagValuesNeverRecorded(t *testing.T) {
	dir := telemetryOn(t)
	args := []string{"push", "-m", "fix acme bug", "--out", "/home/u/secret", "--=/home/u/x", "-fix acme",
		"-marker-dash", "--directive", "-no-acme-mocks", "--option", "-acme-v2", "-rename-acme-login"}
	if _, err := dispatchWithRegistry(args, stubRegistry("push")); err != nil {
		t.Fatal(err)
	}
	_, raw := telemetryLines(t, dir)
	if raw == "" || strings.Contains(raw, "acme") || strings.Contains(raw, "/home/u") ||
		strings.Contains(raw, "marker-dash") || strings.Contains(raw, "no-acme") || strings.Contains(raw, "rename") {
		t.Fatalf("raw = %q", raw)
	}
}

func TestKnownFlagsCoverage(t *testing.T) {
	if len(knownFlags) < 50 {
		t.Fatalf("knownFlags has only %d names", len(knownFlags))
	}
	for _, want := range []string{"json", "out", "days", "session", "root", "cwd", "message", "event", "host", "port", "scope", "directive"} {
		if !slices.Contains(knownFlags, want) {
			t.Errorf("knownFlags lacks %q", want)
		}
	}
	if got := flagNames([]string{"-rename-acme-login", "-acme-notes", "--json"}); !reflect.DeepEqual(got, []string{"json"}) {
		t.Fatalf("flagNames = %v", got)
	}
}

func TestFlagNames(t *testing.T) {
	got := flagNames([]string{"-m", "x", "--out=/p", "--json", "--json", "--", "--late"})
	if want := []string{"json", "m", "out"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("flagNames = %v, want %v", got, want)
	}
}

func TestCommandTelemetryName(t *testing.T) {
	for _, tc := range []struct {
		command string
		args    []string
		want    string
	}{
		{"preferences", []string{"pack", "show", "x"}, "preferences pack show"},
		{"preferences", []string{"pack", "/secret"}, "preferences pack"},
		{"preferences", []string{"/secret"}, "preferences"},
		{"feedback", []string{"await"}, "feedback await"},
		{"comment", []string{"main.go:3", "body"}, "comment"},
		{"telemetry", []string{"export"}, "telemetry export"},
	} {
		if got := commandTelemetryName(tc.command, tc.args); got != tc.want {
			t.Errorf("%s %v = %q, want %q", tc.command, tc.args, got, tc.want)
		}
	}
}

func TestPositionalPathRecordsReview(t *testing.T) {
	dir := telemetryOn(t)
	old := runReviewForPositionalCLI
	runReviewForPositionalCLI = func([]string) error { return nil }
	t.Cleanup(func() { runReviewForPositionalCLI = old })
	runPositionalCLI([]string{"/home/u/secret-plan.md"})
	events, raw := telemetryLines(t, dir)
	if len(events) != 1 || events[0]["name"] != "review" || strings.Contains(raw, "secret-plan") {
		t.Fatalf("events = %v raw = %q", events, raw)
	}
}

func TestHookInvocationRecordsNoCommandEvent(t *testing.T) {
	dir := telemetryOn(t)
	marked := false
	old := markHookProcess
	markHookProcess = func() { marked = true }
	t.Cleanup(func() { markHookProcess = old })
	for _, sub := range []string{"hook", "statusline"} {
		marked = false
		if _, err := dispatchWithRegistry([]string{"preferences", sub, "--x"}, stubRegistry("preferences")); err != nil {
			t.Fatal(err)
		}
		if !marked {
			t.Errorf("%s did not mark the hook process", sub)
		}
	}
	if events, _ := telemetryLines(t, dir); len(events) != 0 {
		t.Fatalf("events = %v", events)
	}
}

// TestExitRecordsCode runs clicmd.Exit in a child process, since it ends the
// process, and reads the end event it left behind.
func TestExitRecordsCode(t *testing.T) {
	if os.Getenv("HUNKYARD_TEST_EXIT") == "1" {
		clicmd.BeforeExit = endCommandTelemetry
		startCommandTelemetry("stop", nil)
		clicmd.Exit(clicmd.ExitError{Code: 3, Err: errors.New("boom")})
		return
	}
	dir := t.TempDir()
	cmd := exec.Command(os.Args[0], "-test.run=^TestExitRecordsCode$")
	cmd.Env = append(os.Environ(), "HUNKYARD_TEST_EXIT=1", "HUNKYARD_TELEMETRY=1", "HUNKYARD_TELEMETRY_DIR="+dir)
	_ = cmd.Run()
	events, _ := telemetryLines(t, dir)
	if len(events) != 2 || events[1]["phase"] != "end" || events[1]["exit"] != float64(3) {
		t.Fatalf("events = %v", events)
	}
}
