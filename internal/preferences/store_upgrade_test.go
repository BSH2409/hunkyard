package preferences

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func backupDirs(t *testing.T, s *Store) []string {
	t.Helper()
	matches, err := filepath.Glob(s.dataPath("backups", "*-format-*"))
	if err != nil {
		t.Fatal(err)
	}
	return matches
}

func TestUpgradeFormat1To2(t *testing.T) {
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
	if result.FromFormat != 1 || result.ToFormat != 2 || !strings.HasSuffix(result.BackupDir, "-format-1") {
		t.Fatalf("result = %+v", result)
	}
	if marker := readStoreMarker(t, s); marker["format"] != float64(2) {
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
	if err != nil || result.ToFormat != 2 {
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
	if !strings.HasPrefix(stderr.String(), "Upgraded the preference store to format 2 (backup: ") {
		t.Fatalf("stderr = %q", stderr.String())
	}
	if format, _ := s.loadStoreFormat(); format != 2 {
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
	if err != nil || result.ToFormat != 2 {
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
	if err != nil || result.ToFormat != 2 {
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
			if format, _ := target.loadStoreFormat(); format != 2 {
				t.Errorf("target store format = %d, want 2", format)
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
