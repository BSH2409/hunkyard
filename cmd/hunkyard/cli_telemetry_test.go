package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/BSH2409/hunkyard/internal/testutil"
)

func telemetryHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	testutil.SetHome(t, home)
	t.Setenv("HUNKYARD_TELEMETRY_DIR", filepath.Join(home, "telemetry"))
	return home
}

func runTelemetryCmd(t *testing.T, args ...string) string {
	t.Helper()
	var out bytes.Buffer
	if err := telemetryCommand(args, &out); err != nil {
		t.Fatalf("telemetry %v: %v", args, err)
	}
	return out.String()
}

func TestTelemetryOnOff(t *testing.T) {
	home := telemetryHome(t)
	cfg := filepath.Join(home, ".hunkyard.config.json")
	if err := os.WriteFile(cfg, []byte(`{"port":4321,"quiet":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		arg  string
		want bool
	}{{"on", true}, {"off", false}} {
		runTelemetryCmd(t, tc.arg)
		var m map[string]any
		data, _ := os.ReadFile(cfg)
		if err := json.Unmarshal(data, &m); err != nil {
			t.Fatal(err)
		}
		if m["telemetry"] != tc.want || m["port"] != float64(4321) || m["quiet"] != true {
			t.Fatalf("after %s config = %s", tc.arg, data)
		}
	}
}

func TestTelemetryStatusJSON(t *testing.T) {
	telemetryHome(t)
	dir := os.Getenv("HUNKYARD_TELEMETRY_DIR")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	today := time.Now().Format("2006-01-02")
	yesterday := time.Now().AddDate(0, 0, -1).Format("2006-01-02")
	os.WriteFile(filepath.Join(dir, "events-"+yesterday+".jsonl"), []byte("12345\n"), 0o600)
	os.WriteFile(filepath.Join(dir, "events-"+today+".jsonl"), []byte("123\n"), 0o600)
	runTelemetryCmd(t, "on")
	var got map[string]any
	if err := json.Unmarshal([]byte(runTelemetryCmd(t, "status", "--json")), &got); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"enabled": true, "source": "config", "dir": dir, "files": float64(2), "bytes": float64(10), "oldest": yesterday, "newest": today}
	for k, v := range want {
		if got[k] != v {
			t.Fatalf("%s = %v, want %v (all: %v)", k, got[k], v, got)
		}
	}
	if len(got) != len(want) {
		t.Fatalf("fields = %v", got)
	}
}

func TestTelemetryExportMessage(t *testing.T) {
	telemetryHome(t)
	dir := os.Getenv("HUNKYARD_TELEMETRY_DIR")
	os.MkdirAll(dir, 0o700)
	today := time.Now().Format("2006-01-02")
	os.WriteFile(filepath.Join(dir, "events-"+today+".jsonl"), []byte(`{"kind":"command"}`+"\n"), 0o600)
	runTelemetryCmd(t, "off")
	archive := filepath.Join(t.TempDir(), "out.tar.gz")
	out := runTelemetryCmd(t, "export", "--out", archive)
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if lines[0] != archive || lines[1] != "contains counts, durations, versions and hashed IDs; no prompts, code, paths or names." {
		t.Fatalf("output = %q", out)
	}
	if !strings.Contains(out, "off") {
		t.Fatalf("off notice missing: %q", out)
	}
	if _, err := os.Stat(archive); err != nil {
		t.Fatal(err)
	}
}

func TestTelemetryUsageErrors(t *testing.T) {
	telemetryHome(t)
	for _, args := range [][]string{nil, {"bogus"}, {"on", "x"}, {"export", "--days", "-1"}, {"status", "--x"}} {
		if err := telemetryCommand(args, &bytes.Buffer{}); err == nil {
			t.Fatalf("%v: want error", args)
		}
	}
}
