package preferences

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/BSH2409/hunkyard/internal/telemetry"
)

func TestMaintenanceEventTriggerAndCounts(t *testing.T) {
	for _, trigger := range []string{"session_start", "background", "cli"} {
		t.Run(trigger, func(t *testing.T) {
			read := telemetryOn(t)
			s := storeWithPending(t)
			if trigger != "cli" {
				s.trigger = trigger
			}
			calls := 0
			if result, err := s.runAutomaticMaintenance(context.Background(), claudeMaintenance, false, validProposalRunner(t, s, &calls)); err != nil || result["status"] != "success" {
				t.Fatalf("result %v err %v", result, err)
			}
			ev := onlyEvent(t, read(), "maintenance")
			counts, _ := ev["counts"].(map[string]any)
			if ev["job"] != "maintenance" || ev["trigger"] != trigger || ev["outcome"] != "success" || counts["ignored"] != float64(1) || counts["processed"] != float64(1) {
				t.Fatalf("event: %v", ev)
			}
			if _, ok := ev["duration_ms"]; !ok {
				t.Fatal("no duration")
			}
			if _, ok := ev["error_class"]; ok {
				t.Fatalf("success has an error class: %v", ev)
			}
		})
	}
}

func TestMaintenanceFailureEventCarriesTheErrorClass(t *testing.T) {
	read := telemetryOn(t)
	s := storeWithPending(t)
	runner := func(context.Context, []string, []string, string, []byte) ([]byte, error) {
		return nil, errors.New("exec failed in /home/someone/secret-project")
	}
	if result, _ := s.runAutomaticMaintenance(context.Background(), claudeMaintenance, false, runner); result["status"] != "failed" {
		t.Fatalf("result %v", result)
	}
	ev := onlyEvent(t, read(), "maintenance")
	if ev["outcome"] != "failed" || ev["error_class"] != "command_failed" || ev["trigger"] != "cli" {
		t.Fatalf("event: %v", ev)
	}
	if raw, _ := json.Marshal(ev); strings.Contains(string(raw), "secret-project") {
		t.Fatalf("event leaks the error text: %s", raw)
	}
}

func TestMaintenanceWithoutWorkRecordsNothing(t *testing.T) {
	read := telemetryOn(t)
	s := testStore(t)
	if result, _ := s.runAutomaticMaintenance(context.Background(), claudeMaintenance, false, nil); result["status"] != "no_work" {
		t.Fatalf("result %v", result)
	}
	if got := eventsOf(read(), "maintenance"); len(got) != 0 {
		t.Fatalf("events: %v", got)
	}
}

func TestPolishEvent(t *testing.T) {
	read := telemetryOn(t)
	s, ids := autoPolishFixture(t)
	movableClock(s, autoPolishStart)
	fakeLookPath(t, "claude")
	s.trigger = "background"
	answer := polishText(t, map[string]any{"action": "reword", "rule_id": ids["g1"], "directive": "Start boolean helper names with is_ or has_."})
	prompts := []string{}
	fakeAdvice(t, answering(t, &prompts, answer))
	s.runAutoPolish(context.Background(), polishOn, claudeSet, autoPolishRequest{})
	ev := onlyEvent(t, read(), "maintenance")
	counts, _ := ev["counts"].(map[string]any)
	if ev["job"] != "polish" || ev["trigger"] != "background" || ev["outcome"] != "success" || counts["calls"] != float64(1) || counts["reworded"] != float64(1) {
		t.Fatalf("event: %v", ev)
	}
	if raw, _ := json.Marshal(ev); strings.Contains(string(raw), "boolean") || strings.Contains(string(raw), ids["g1"]) {
		t.Fatalf("event leaks rule text or ID: %s", raw)
	}
}

func TestBackgroundStartsCarryTheirTrigger(t *testing.T) {
	var started []string
	previous := startDetached
	startDetached = func(argv []string, logPath string) error { started = argv; return nil }
	t.Cleanup(func() { startDetached = previous })
	s := storeWithPending(t)
	if value := s.StartAutoRun(claudeMaintenance, JobMaintenance); value["status"] != RunStarted {
		t.Fatalf("value %v", value)
	}
	if !slices.Contains(started, "background") {
		t.Fatalf("argv %v lacks the background trigger", started)
	}
	started = nil
	_, _ = s.startAutoMaintenance("--trigger", "session_start")
	if !slices.Contains(started, "session_start") {
		t.Fatalf("argv %v", started)
	}
}

func TestTriggerOfAcceptsOnlyTheKnownTriggers(t *testing.T) {
	for flag, want := range map[string]string{"session_start": "session_start", "background": "background", "cron": "cron", "bogus": "", "": ""} {
		if got := triggerOf(flag); got != want {
			t.Errorf("triggerOf(%q) = %q, want %q", flag, got, want)
		}
	}
}

func TestPackEvents(t *testing.T) {
	read := telemetryOn(t)
	s := testStore(t)
	clock := movableClock(s, time.Date(2026, 8, 19, 12, 0, 0, 0, time.UTC))
	tick := func() { *clock = clock.Add(time.Minute) }
	repo := packRepository(t, s)
	source := packSource{Git: repo + "/.git"}
	if _, err := s.installPack(packSource{Git: repo + "/.git", Subdir: "packs/tidy"}, nil, false); err != nil {
		t.Fatal(err)
	}
	if got := eventsOf(read(), "pack"); len(got) != 0 {
		t.Fatalf("preview recorded: %v", got)
	}
	source.Subdir = "packs/tidy"
	if _, err := s.installPack(source, nil, true); err != nil {
		t.Fatal(err)
	}
	install := onlyEvent(t, read(), "pack")
	if install["action"] != "install" || install["pack"] != telemetry.PackLabel("shared-tidy", repo+"/.git") || install["rules"] != float64(2) {
		t.Fatalf("install event: %v", install)
	}
	if install["pack"] == "shared-tidy" || !strings.HasPrefix(install["pack"].(string), "private-") {
		t.Fatalf("private pack name leaked: %v", install)
	}

	tick()
	if _, err := s.MutePackRule("shared-tidy", "group-methods", true); err != nil {
		t.Fatal(err)
	}
	tick()
	if _, err := s.MutePackRule("shared-tidy", "group-methods", true); err != nil {
		t.Fatal(err)
	}
	tick()
	if _, err := s.MutePackRule("shared-tidy", "group-methods", false); err != nil {
		t.Fatal(err)
	}
	tick()
	if _, err := s.SetPackEnabled("shared-tidy", false); err != nil {
		t.Fatal(err)
	}
	tick()
	if _, err := s.SetPackEnabled("shared-tidy", true); err != nil {
		t.Fatal(err)
	}
	tick()
	if _, err := s.removePack("shared-tidy"); err != nil {
		t.Fatal(err)
	}
	var actions []string
	for _, ev := range eventsOf(read(), "pack") {
		actions = append(actions, ev["action"].(string))
		if !strings.HasPrefix(ev["pack"].(string), "private-") {
			t.Fatalf("pack label %v", ev["pack"])
		}
	}
	if want := []string{"install", "mute", "unmute", "disable", "enable", "remove"}; !slices.Equal(actions, want) {
		t.Fatalf("actions %v, want %v", actions, want)
	}
}

func TestPackEventNamesThePublicPack(t *testing.T) {
	read := telemetryOn(t)
	s := testStore(t)
	s.recordPack("update", "shared-tidy", "https://github.com/BSH2409/hunkyard-packs.git", 3)
	ev := onlyEvent(t, read(), "pack")
	if ev["pack"] != "shared-tidy" || ev["action"] != "update" || ev["rules"] != float64(3) {
		t.Fatalf("event: %v", ev)
	}
}

func TestPackUpdateAndKitEvents(t *testing.T) {
	read := telemetryOn(t)
	s := testStore(t)
	repo := packRepository(t, s)
	if _, err := s.installKit(packSource{Git: repo + "/.git"}, "kits/craft.json", nil, nil, true); err != nil {
		t.Fatal(err)
	}
	events := eventsOf(read(), "pack")
	var actions []string
	for _, ev := range events {
		actions = append(actions, ev["action"].(string))
	}
	if want := []string{"install", "kit_install"}; !slices.Equal(actions, want) {
		t.Fatalf("actions %v, want %v", actions, want)
	}
	// Change a rule so the update touches the pack.
	path := filepath.Join(repo, "packs", "tidy", "reference", "go.md")
	data, _ := os.ReadFile(path)
	if err := os.WriteFile(path, []byte(strings.Replace(string(data), "Place a constructor after its type.", "Put a constructor right after its type.", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.sealPack(filepath.Join(repo, "packs", "tidy"), "tidy", "1.0.1", ""); err != nil {
		t.Fatal(err)
	}
	gitIn(t, repo, "add", "-A")
	gitIn(t, repo, "commit", "-q", "-m", "reword")
	if _, err := s.updatePacks(nil, true); err != nil {
		t.Fatal(err)
	}
	events = eventsOf(read(), "pack")
	last := events[len(events)-1]
	if last["action"] != "update" || last["rules"] != float64(1) {
		t.Fatalf("update event: %v", last)
	}
}
