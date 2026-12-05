package selfupdate

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/BSH2409/hunkyard/internal/telemetry"
)

// telemetryOn isolates the telemetry folder and returns a reader of its events.
func telemetryOn(t *testing.T) func() []map[string]any {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "telemetry")
	t.Setenv("HUNKYARD_TELEMETRY_DIR", dir)
	t.Setenv("HUNKYARD_TELEMETRY", "1")
	telemetry.ResetForTest()
	t.Cleanup(telemetry.ResetForTest)
	return func() []map[string]any {
		var events []map[string]any
		files, _ := filepath.Glob(filepath.Join(dir, "events-*.jsonl"))
		for _, name := range files {
			f, err := os.Open(name)
			if err != nil {
				t.Fatal(err)
			}
			scanner := bufio.NewScanner(f)
			for scanner.Scan() {
				var ev map[string]any
				if err := json.Unmarshal(scanner.Bytes(), &ev); err != nil {
					t.Fatal(err)
				}
				events = append(events, ev)
			}
			f.Close()
		}
		return events
	}
}

func onlyUpdateEvent(t *testing.T, events []map[string]any) map[string]any {
	t.Helper()
	var got []map[string]any
	for _, ev := range events {
		if ev["kind"] == "update" {
			got = append(got, ev)
		}
	}
	if len(got) != 1 {
		t.Fatalf("want one update event, got %d in %v", len(got), events)
	}
	return got[0]
}

func TestUpdateCheckEvents(t *testing.T) {
	for _, tc := range []struct {
		name, running, outcome, to string
	}{
		{"newer", "v2.0.0", "newer", "v2.1.0"},
		{"current", "v2.1.0", "current", "v2.1.0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			read := telemetryOn(t)
			setRunningVersion(t, tc.running)
			r := newFakeRelease(t, "v2.1.0", "v2.1.0", 2, []int{1, 2}).serve(t)
			run := runTestUpdate(t, r, UpdateOptions{CheckOnly: true}, testEnvironment(t, installedBinary(t, "old")), "")
			if run.code != 0 {
				t.Fatalf("%+v", run)
			}
			ev := onlyUpdateEvent(t, read())
			if ev["action"] != "check" || ev["outcome"] != tc.outcome || ev["from"] != tc.running || ev["to"] != tc.to {
				t.Fatalf("event: %v", ev)
			}
			if _, ok := ev["error_class"]; ok {
				t.Fatalf("update event has an error class: %v", ev)
			}
		})
	}
}

func TestUpdateCheckErrorEvent(t *testing.T) {
	read := telemetryOn(t)
	setRunningVersion(t, "v2.0.0")
	r := newFakeRelease(t, "v2.1.0", "v2.1.0", 2, []int{1, 2}).serve(t)
	r.baseURL += "/missing"
	if code := r.refreshUpdateCheck(context.Background()); code != 1 {
		t.Fatalf("code %d", code)
	}
	ev := onlyUpdateEvent(t, read())
	if ev["action"] != "check" || ev["outcome"] != "error" || ev["from"] != "v2.0.0" {
		t.Fatalf("event: %v", ev)
	}
}

func TestBackgroundCheckEvent(t *testing.T) {
	read := telemetryOn(t)
	setRunningVersion(t, "v2.0.0")
	testEnvironment(t, installedBinary(t, "old"))
	r := newFakeRelease(t, "v2.1.0", "v2.1.0", 2, []int{1, 2}).serve(t)
	if code := r.refreshUpdateCheck(context.Background()); code != 0 {
		t.Fatalf("code %d", code)
	}
	ev := onlyUpdateEvent(t, read())
	if ev["action"] != "check" || ev["outcome"] != "newer" || ev["to"] != "v2.1.0" {
		t.Fatalf("event: %v", ev)
	}
}

func TestUpdateInstallEvents(t *testing.T) {
	t.Run("ok", func(t *testing.T) {
		read := telemetryOn(t)
		setRunningVersion(t, "v2.0.0")
		env := testEnvironment(t, installedBinary(t, "old"))
		writeStoreFormat(t, env.preferencesRoot, 2)
		r := newFakeRelease(t, "v2.1.0", "v2.1.0", 2, []int{1, 2}).serve(t)
		if run := runTestUpdate(t, r, UpdateOptions{}, env, ""); run.code != 0 {
			t.Fatalf("%+v", run)
		}
		ev := onlyUpdateEvent(t, read())
		if ev["action"] != "install" || ev["outcome"] != "ok" || ev["from"] != "v2.0.0" || ev["to"] != "v2.1.0" {
			t.Fatalf("event: %v", ev)
		}
	})
	t.Run("error", func(t *testing.T) {
		read := telemetryOn(t)
		setRunningVersion(t, "v2.0.0")
		release := newFakeRelease(t, "v1.2.0", "v1.2.0", 1, []int{1})
		delete(release.files, "release.json")
		run := runTestUpdate(t, release.serve(t), UpdateOptions{ToVersion: "v1.2.0", AssumeYes: true}, testEnvironment(t, installedBinary(t, "old")), "")
		if run.code != 1 {
			t.Fatalf("%+v", run)
		}
		ev := onlyUpdateEvent(t, read())
		if ev["action"] != "install" || ev["outcome"] != "error" || ev["to"] != "v1.2.0" {
			t.Fatalf("event: %v", ev)
		}
	})
}
