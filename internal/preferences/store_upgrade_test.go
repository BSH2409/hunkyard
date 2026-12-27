package preferences

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func backupDirs(t *testing.T, s *Store) []string {
	t.Helper()
	matches, err := filepath.Glob(s.dataPath("backups", "*-format-*"))
	if err != nil {
		t.Fatal(err)
	}
	return matches
}

func TestUpgradeFormat1ToCurrent(t *testing.T) {
	s := formatOneStore(t)
	for name, content := range map[string]string{"guards.json": "{}", "sessions/s1.json": "{}", "hook-health.json": "{}"} {
		if err := os.MkdirAll(filepath.Dir(s.dataPath(name)), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(s.dataPath(name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	currentTarget, err := os.Readlink(s.dataPath("current"))
	if err != nil {
		t.Fatal(err)
	}
	result, err := s.upgradeFormat()
	if err != nil {
		t.Fatal(err)
	}
	if result.FromFormat != 1 || result.ToFormat != CurrentStoreFormat || !strings.HasSuffix(result.BackupDir, "-format-1") {
		t.Fatalf("result = %+v", result)
	}
	if marker := readStoreMarker(t, s); marker["format"] != float64(CurrentStoreFormat) {
		t.Fatalf("marker = %v", marker)
	}
	backupTarget, err := os.Readlink(filepath.Join(result.BackupDir, "current"))
	if err != nil || backupTarget != currentTarget {
		t.Fatalf("backup current = %q, %v; want %q", backupTarget, err, currentTarget)
	}
	if _, err := os.Stat(filepath.Join(result.BackupDir, filepath.FromSlash(currentTarget), "manifest.json")); err != nil {
		t.Fatalf("backup lacks the current generation: %v", err)
	}
	if _, err := os.Stat(filepath.Join(result.BackupDir, "guards.json")); err != nil {
		t.Fatalf("backup lacks guards.json: %v", err)
	}
	for _, skipped := range []string{"sessions", "hook-health.json", "backups", ".generation.lock"} {
		if _, err := os.Lstat(filepath.Join(result.BackupDir, skipped)); !os.IsNotExist(err) {
			t.Fatalf("backup holds %s", skipped)
		}
	}
	if _, err := s.loadCurrent(); err != nil {
		t.Fatalf("store unreadable after upgrade: %v", err)
	}
}

func TestUpgradeIsIdempotent(t *testing.T) {
	s := formatOneStore(t)
	if _, err := s.upgradeFormat(); err != nil {
		t.Fatal(err)
	}
	result, err := s.upgradeFormat()
	if err != nil || result != (StoreUpgrade{}) {
		t.Fatalf("second upgrade = %+v, %v; want zero", result, err)
	}
	if got := backupDirs(t, s); len(got) != 1 {
		t.Fatalf("backups = %v", got)
	}
}

func TestUpgradeCrashBeforeMarker(t *testing.T) {
	s := formatOneStore(t)
	crash := errors.New("crash")
	s.fault = func(stage string) error {
		if stage == "before_marker" {
			return crash
		}
		return nil
	}
	if _, err := s.upgradeFormat(); !errors.Is(err, crash) {
		t.Fatalf("upgrade error = %v", err)
	}
	if format, _ := s.loadStoreFormat(); format != 1 {
		t.Fatalf("format after crash = %d, want 1", format)
	}
	s.fault = nil
	result, err := s.upgradeFormat()
	if err != nil || result.ToFormat != CurrentStoreFormat {
		t.Fatalf("rerun = %+v, %v", result, err)
	}
	if got := backupDirs(t, s); len(got) != 1 || got[0] != result.BackupDir {
		t.Fatalf("backups = %v, result %s; want the first backup reused", got, result.BackupDir)
	}
}

func TestUpgradeRefusesNewer(t *testing.T) {
	s := testStore(t)
	if _, err := s.commitGeneration(emptyGeneration()); err != nil {
		t.Fatal(err)
	}
	writeStoreMarker(t, s, `{"format":99,"written_by":"v9.0.0"}`)
	var tooNew *StoreTooNewError
	if _, err := s.upgradeFormat(); !errors.As(err, &tooNew) {
		t.Fatalf("upgrade error = %v", err)
	}
	if got := backupDirs(t, s); len(got) != 0 {
		t.Fatalf("backups = %v", got)
	}
}

func TestUpgradeEmptyStoreDoesNothing(t *testing.T) {
	s := testStore(t)
	result, err := s.upgradeFormat()
	if err != nil || result != (StoreUpgrade{}) {
		t.Fatalf("upgrade = %+v, %v", result, err)
	}
	if _, err := os.Stat(s.config.Root); !os.IsNotExist(err) {
		t.Fatal("upgrade wrote an empty store")
	}
}

func TestRunUpgradesBeforeCommand(t *testing.T) {
	s := formatOneStore(t)
	var stdout, stderr bytes.Buffer
	if code := Run([]string{"list", "--json", "--root", s.config.Root}, strings.NewReader(""), &stdout, &stderr); code != 0 {
		t.Fatalf("list exit %d: %s %s", code, stdout.String(), stderr.String())
	}
	if !strings.HasPrefix(stderr.String(), fmt.Sprintf("Upgraded the preference store to format %d (backup: ", CurrentStoreFormat)) {
		t.Fatalf("stderr = %q", stderr.String())
	}
	if format, _ := s.loadStoreFormat(); format != CurrentStoreFormat {
		t.Fatalf("format = %d", format)
	}
}

func TestRunRefusesNewerStore(t *testing.T) {
	s := testStore(t)
	if _, err := s.commitGeneration(emptyGeneration()); err != nil {
		t.Fatal(err)
	}
	writeStoreMarker(t, s, `{"format":99,"written_by":"v9.0.0"}`)
	var stdout, stderr bytes.Buffer
	if code := Run([]string{"list", "--json", "--root", s.config.Root}, strings.NewReader(""), &stdout, &stderr); code != 3 {
		t.Fatalf("list exit %d", code)
	}
	if !strings.Contains(stderr.String(), `Run "hunkyard update".`) {
		t.Fatalf("stderr = %q", stderr.String())
	}
}

func TestHookDoesNotUpgrade(t *testing.T) {
	s := formatOneStore(t)
	var stdout, stderr bytes.Buffer
	Run([]string{"hook", "--event", "SessionStart", "--root", s.config.Root}, strings.NewReader(`{"session_id":"s","cwd":"`+t.TempDir()+`"}`), &stdout, &stderr)
	if _, err := os.Stat(s.dataPath("store.json")); !os.IsNotExist(err) {
		t.Fatal("hook wrote store.json")
	}
	if got := backupDirs(t, s); len(got) != 0 {
		t.Fatalf("hook took a backup: %v", got)
	}
}

func TestUpgradeCrashAfterPublishDoesNotRepeatSteps(t *testing.T) {
	s := formatOneStore(t)
	runs := 0
	previous := storeUpgradeSteps
	storeUpgradeSteps = []storeUpgradeStep{{fromFormat: 1, upgrade: func(current *generation) (*generation, error) {
		runs++
		next := *current
		next.ProcessedIDs = append(append([]string{}, current.ProcessedIDs...), "obs_upgraded")
		return &next, nil
	}}}
	t.Cleanup(func() { storeUpgradeSteps = previous })
	crash := errors.New("crash")
	s.fault = func(stage string) error {
		if stage == "before_marker" {
			return crash
		}
		return nil
	}
	if _, err := s.upgradeFormat(); !errors.Is(err, crash) {
		t.Fatalf("upgrade error = %v", err)
	}
	s.fault = nil
	result, err := s.upgradeFormat()
	if err != nil || result.ToFormat != CurrentStoreFormat {
		t.Fatalf("rerun = %+v, %v", result, err)
	}
	if runs != 1 {
		t.Fatalf("upgrade step ran %d times, want 1", runs)
	}
	backups := backupDirs(t, s)
	if len(backups) != 1 || result.BackupDir != backups[0] {
		t.Fatalf("backups = %v, result %s", backups, result.BackupDir)
	}
	current, err := s.loadCurrent()
	if err != nil {
		t.Fatal(err)
	}
	if len(current.ProcessedIDs) != 1 || current.ProcessedIDs[0] != "obs_upgraded" {
		t.Fatalf("processed ids = %v", current.ProcessedIDs)
	}
	if _, err := os.Stat(filepath.Join(backups[0], "generations")); err != nil {
		t.Fatal(err)
	}
}

func TestUpgradeMarkerWithoutGeneration(t *testing.T) {
	s := testStore(t)
	writeStoreMarker(t, s, `{"format":1,"written_by":"v2.0.0"}`)
	result, err := s.upgradeFormat()
	if err != nil || result.ToFormat != CurrentStoreFormat {
		t.Fatalf("upgrade = %+v, %v", result, err)
	}
}

func TestRunUpgradesTheRootTheCommandUses(t *testing.T) {
	for _, tc := range []struct {
		name string
		args func(target, other string) []string
	}{
		{"single-dash root", func(target, _ string) []string { return []string{"list", "--json", "-root", target} }},
		{"last root wins", func(target, other string) []string {
			return []string{"list", "--json", "--root", other, "--root=" + target}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			target, other := formatOneStore(t), formatOneStore(t)
			t.Setenv("HUNKYARD_PREFERENCES_HOME", other.config.Root)
			var stdout, stderr bytes.Buffer
			Run(tc.args(target.config.Root, other.config.Root), strings.NewReader(""), &stdout, &stderr)
			if format, _ := target.loadStoreFormat(); format != CurrentStoreFormat {
				t.Errorf("target store format = %d, want %d", format, CurrentStoreFormat)
			}
			if format, _ := other.loadStoreFormat(); format != 1 {
				t.Errorf("other store format = %d, want 1 (untouched)", format)
			}
		})
	}
}

func TestDryRunDoesNotUpgrade(t *testing.T) {
	s := formatOneStore(t)
	var stdout, stderr bytes.Buffer
	Run([]string{"maintain", "--dry-run", "--json", "--root", s.config.Root}, strings.NewReader(""), &stdout, &stderr)
	if format, _ := s.loadStoreFormat(); format != 1 {
		t.Fatalf("dry run upgraded the store to format %d", format)
	}
	if got := backupDirs(t, s); len(got) != 0 {
		t.Fatalf("dry run took a backup: %v", got)
	}
}

func TestDoctorReportsNewerStoreAsJSON(t *testing.T) {
	s := testStore(t)
	if _, err := s.commitGeneration(emptyGeneration()); err != nil {
		t.Fatal(err)
	}
	writeStoreMarker(t, s, `{"format":99,"written_by":"v9.0.0"}`)
	var stdout, stderr bytes.Buffer
	if code := Run([]string{"doctor", "--json", "--root", s.config.Root}, strings.NewReader(""), &stdout, &stderr); code != 0 {
		t.Fatalf("doctor exit %d: %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), `"name":"store_format"`) || !strings.Contains(stdout.String(), "format 99") {
		t.Fatalf("doctor output = %s", stdout.String())
	}
}

func TestStoreFormatAtWithoutStore(t *testing.T) {
	if format, err := StoreFormatAt(filepath.Join(t.TempDir(), "none")); err != nil || format != 0 {
		t.Fatalf("StoreFormatAt(no store) = %d, %v; want 0", format, err)
	}
}

func TestUpgradeRemovesStagingLeftByAKilledUpgrade(t *testing.T) {
	s := formatOneStore(t)
	stale := s.dataPath("backups", ".format-123456")
	if err := os.MkdirAll(filepath.Join(stale, "generations"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := s.upgradeFormat(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(stale); !os.IsNotExist(err) {
		t.Fatalf("staging folder from a killed upgrade is still there: %v", err)
	}
}

// formatTwoStoreWithSourcePack is a store as Hunkyard 2.x left it with the
// code-like-him source pack imported: two source-pack rules that other rules
// link to, the pack's folder, its metadata in the generation and the root
// mirror of that metadata.
func formatTwoStoreWithSourcePack(t *testing.T) *Store {
	t.Helper()
	s := testStore(t)
	citation := map[string]any{"file": "SKILL.md", "digest": strings.Repeat("a", 64)}
	base := func(id, directive, origin, status string, surfaces ...string) rule {
		r := ruleFixture("global")
		r["id"], r["directive"], r["origin"], r["status"], r["surfaces"] = id, directive, origin, status, surfaces
		return r
	}
	sourceCore := base("src_core", "Keep functions small.", "source_pack", "active", "naming", "testing")
	sourceCore["load_tier"], sourceCore["source_pack"], sourceCore["source_ref"], sourceCore["supersedes"] = "core", "code-like-him", citation, []string{"rule_old"}
	sourceSurface := base("src_surface", "Name tests after behaviour.", "source_pack", "superseded", "testing")
	sourceSurface["load_tier"], sourceSurface["source_pack"], sourceSurface["source_ref"] = "surface", "code-like-him", citation
	sourceSurface["superseded_by"], sourceSurface["conflicts_with"] = "feedback_successor", []string{"rule_conflict"}
	successor := base("feedback_successor", "Name tests after the behaviour they check.", "feedback", "active", "testing")
	successor["accepted_at"], successor["supersedes"] = "2026-08-19T12:00:00Z", []string{"src_surface"}
	conflict := base("rule_conflict", "Name tests after the method they call.", "inferred", "conflicted", "testing")
	conflict["conflicts_with"] = []string{"src_surface"}
	old := base("rule_old", "Write long functions.", "inferred", "superseded", "naming")
	old["superseded_by"] = "src_core"

	id := "g-format-two"
	dir := s.dataPath("generations", id)
	documents := map[string]any{
		"rules.yml":                  map[string]any{"schema_version": schemaVersion, "rules": []rule{successor, conflict, old, sourceCore, sourceSurface}},
		"processed-observations.yml": map[string]any{"schema_version": schemaVersion, "ids": []string{}},
		"source-packs.yml":           map[string]any{"schema_version": schemaVersion, "packs": map[string]any{"code-like-him": map[string]any{"digest": strings.Repeat("b", 64), "files": map[string]any{"SKILL.md": citation["digest"]}, "refreshed_at": "2026-08-19T12:00:00Z"}}},
	}
	files := map[string][]byte{"persona/core.md": []byte(generatedHeader + "\n- Keep functions small.\n")}
	for name, document := range documents {
		data, err := yaml.Marshal(document)
		if err != nil {
			t.Fatal(err)
		}
		files[name] = data
	}
	files["../../sources/code-like-him/SKILL.md"] = []byte("# Code like him\n## References\n")
	files["../../source-packs.yml"] = []byte("# Generated by hunkyard-preferences; do not edit.\nschema_version: 1\npacks: {}\n")
	for name, data := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	digests, err := generationDigests(dir)
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := canonicalJSON(map[string]any{"schema_version": schemaVersion, "generation_id": id, "files": digests, "persona_files": []string{"core.md"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), manifest, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("generations/"+id, s.dataPath("current")); err != nil {
		t.Fatal(err)
	}
	writeStoreMarker(t, s, `{"format":2,"written_by":"v2.1.0"}`)
	return s
}

func TestUpgradeFormat2DropsTheSourcePack(t *testing.T) {
	s := formatTwoStoreWithSourcePack(t)
	result, err := UpgradeStore(s.config.Root)
	if err != nil || result.FromFormat != 2 || result.ToFormat != CurrentStoreFormat {
		t.Fatalf("upgrade = %+v, %v", result, err)
	}
	if marker := readStoreMarker(t, s); marker["format"] != float64(CurrentStoreFormat) {
		t.Fatalf("marker = %v", marker)
	}
	current, err := s.loadCurrent()
	if err != nil || current.ID == "g-format-two" {
		t.Fatalf("no upgraded generation published: %v", err)
	}
	if _, err := os.Lstat(s.dataPath("generations", current.ID, "source-packs.yml")); !os.IsNotExist(err) {
		t.Fatalf("upgraded generation still holds source-packs.yml: %v", err)
	}
	want := map[string]string{"feedback_successor": "active", "rule_conflict": "candidate", "rule_old": "candidate"}
	if len(current.Rules.rules) != len(want) {
		t.Fatalf("rules = %v", current.Rules.rules)
	}
	for _, r := range current.Rules.rules {
		id := textField(r["id"])
		if want[id] != r["status"] {
			t.Errorf("%s status = %v, want %q", id, r["status"], want[id])
		}
		for _, link := range []string{"supersedes", "superseded_by", "conflicts_with"} {
			if _, ok := r[link]; ok {
				t.Errorf("%s keeps %s = %v", id, link, r[link])
			}
		}
	}
	if strings.Contains(current.PersonaFiles["core.md"], "Keep functions small") || record(current.Manifest["rules"])["src_core"] != nil {
		t.Fatalf("persona still renders a source-pack rule: %q", current.PersonaFiles["core.md"])
	}
	if audit := s.audit(false); slices.Contains(audit.Errors, "persona_generation_stale") {
		t.Fatalf("audit = %v", audit.Errors)
	}
	for _, gone := range []string{"sources", "source-packs.yml"} {
		if _, err := os.Lstat(s.dataPath(gone)); !os.IsNotExist(err) {
			t.Errorf("%s survived the upgrade: %v", gone, err)
		}
	}
	for _, kept := range []string{"sources/code-like-him/SKILL.md", "source-packs.yml", "generations/g-format-two/rules.yml"} {
		if _, err := os.Stat(filepath.Join(result.BackupDir, filepath.FromSlash(kept))); err != nil {
			t.Errorf("backup lacks %s: %v", kept, err)
		}
	}
}

func TestUpgradeFormat2FinishesAnInterruptedCleanup(t *testing.T) {
	s := formatTwoStoreWithSourcePack(t)
	crash := errors.New("crash")
	s.fault = func(stage string) error {
		if stage == "source_pack_folder_removed" {
			return crash
		}
		return nil
	}
	if _, err := s.upgradeFormat(); !errors.Is(err, crash) {
		t.Fatalf("upgrade error = %v", err)
	}
	if format, _ := s.loadStoreFormat(); format != 2 {
		t.Fatalf("format after an interrupted cleanup = %d, want 2", format)
	}
	if _, err := os.Lstat(s.dataPath("source-packs.yml")); err != nil {
		t.Fatalf("the interrupted cleanup should have left the mirror: %v", err)
	}
	s.fault = nil
	result, err := s.upgradeFormat()
	if err != nil || result.ToFormat != CurrentStoreFormat {
		t.Fatalf("rerun = %+v, %v", result, err)
	}
	if _, err := os.Lstat(s.dataPath("source-packs.yml")); !os.IsNotExist(err) {
		t.Fatalf("rerun left the mirror: %v", err)
	}
	if got := backupDirs(t, s); len(got) != 1 || got[0] != result.BackupDir {
		t.Fatalf("backups = %v, result %s; want the first backup reused", got, result.BackupDir)
	}
}

func TestFormat2StoreWithSourcePackStaysReadable(t *testing.T) {
	s := formatTwoStoreWithSourcePack(t)
	current, err := s.loadCurrent()
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range current.Rules.rules {
		if strings.HasPrefix(textField(r["id"]), "src_") {
			t.Fatalf("source-pack rule loaded: %v", r)
		}
	}
	cwd := t.TempDir()
	for _, event := range []string{"SessionStart", "UserPromptSubmit"} {
		response := hookResponse(t, s, event, map[string]any{"session_id": "s1", "cwd": cwd, "source": "startup", "prompt": "name the tests"})
		if context := textField(record(response["hookSpecificOutput"])["additionalContext"]); strings.Contains(context, "Keep functions small") {
			t.Fatalf("%s loaded a source-pack rule: %q", event, context)
		}
	}
	if _, err := s.commitGeneration(emptyGeneration()); !errors.Is(err, errStoreFormatOutdated) {
		t.Fatalf("commit on a format-2 store: %v, want errStoreFormatOutdated", err)
	}
	if format, _ := s.loadStoreFormat(); format != 2 {
		t.Fatalf("reading upgraded the store to format %d", format)
	}
	if _, err := os.Lstat(s.dataPath("sources")); err != nil {
		t.Fatalf("reading removed the source pack: %v", err)
	}
}
