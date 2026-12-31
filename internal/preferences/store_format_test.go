package preferences

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeStoreMarker(t *testing.T, s *Store, content string) {
	t.Helper()
	if err := os.MkdirAll(s.dataPath(), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.dataPath("store.json"), []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

func readStoreMarker(t *testing.T, s *Store) map[string]any {
	t.Helper()
	data, err := os.ReadFile(s.dataPath("store.json"))
	if err != nil {
		t.Fatal(err)
	}
	marker := map[string]any{}
	if err := json.Unmarshal(data, &marker); err != nil {
		t.Fatal(err)
	}
	return marker
}

func formatOneStore(t *testing.T) *Store {
	t.Helper()
	s := testStore(t)
	if _, err := s.commitGeneration(emptyGeneration()); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(s.dataPath("store.json")); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestLoadCurrentRejectsNewerFormat(t *testing.T) {
	s := testStore(t)
	if _, err := s.commitGeneration(emptyGeneration()); err != nil {
		t.Fatal(err)
	}
	writeStoreMarker(t, s, `{"format":99,"written_by":"v9.0.0"}`)
	_, err := s.loadCurrent()
	var tooNew *StoreTooNewError
	if !errors.As(err, &tooNew) || tooNew.Format != 99 {
		t.Fatalf("loadCurrent() error = %v, want StoreTooNewError", err)
	}
	want := `This preference store was upgraded by Hunkyard v9.0.0 (format 99). Run "hunkyard update".`
	if err.Error() != want {
		t.Fatalf("error text = %q, want %q", err.Error(), want)
	}
}

func TestStoreFormatDefaults(t *testing.T) {
	empty := testStore(t)
	if got, err := empty.loadStoreFormat(); err != nil || got != CurrentStoreFormat {
		t.Fatalf("empty store format = %d, %v; want %d", got, err, CurrentStoreFormat)
	}
	old := formatOneStore(t)
	if got, err := old.loadStoreFormat(); err != nil || got != 1 {
		t.Fatalf("unmarked store format = %d, %v; want 1", got, err)
	}
	if got, err := StoreFormatAt(old.config.Root); err != nil || got != 1 {
		t.Fatalf("StoreFormatAt = %d, %v; want 1", got, err)
	}
}

func TestStoreFormatRejectsInvalidMarker(t *testing.T) {
	s := testStore(t)
	writeStoreMarker(t, s, `{"format":"two"}`)
	if _, err := s.loadStoreFormat(); err == nil {
		t.Fatal("invalid marker accepted")
	}
}

func TestCommitWritesMarker(t *testing.T) {
	s := testStore(t)
	if _, err := s.commitGeneration(emptyGeneration()); err != nil {
		t.Fatal(err)
	}
	marker := readStoreMarker(t, s)
	if marker["format"] != float64(CurrentStoreFormat) || marker["written_by"] == "" {
		t.Fatalf("marker = %v", marker)
	}
}

func TestCommitRefusesOlderFormat(t *testing.T) {
	s := formatOneStore(t)
	before, err := os.Readlink(s.dataPath("current"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.commitGeneration(emptyGeneration()); !errors.Is(err, errStoreFormatOutdated) {
		t.Fatalf("commit on a format-1 store: %v, want errStoreFormatOutdated", err)
	}
	after, _ := os.Readlink(s.dataPath("current"))
	if after != before {
		t.Fatal("current changed")
	}
	if _, err := os.Stat(filepath.Join(s.dataPath(), "store.json")); !os.IsNotExist(err) {
		t.Fatal("marker written on a refused commit")
	}
}

func TestReadableStoreFormats(t *testing.T) {
	got := ReadableStoreFormats()
	if len(got) == 0 || got[0] != minReadableStoreFormat || got[len(got)-1] != CurrentStoreFormat {
		t.Fatalf("ReadableStoreFormats() = %v", got)
	}
}

func TestDoctorReportsStoreFormat(t *testing.T) {
	s := testStore(t)
	if check := doctorCheck(s.doctor(), "store_format"); check == nil || check.Status != "ok" || check.Detail != fmt.Sprintf("format %d", CurrentStoreFormat) {
		t.Fatalf("store_format check = %v", check)
	}
	writeStoreMarker(t, s, `{"format":99,"written_by":"v9.0.0"}`)
	if check := doctorCheck(s.doctor(), "store_format"); check == nil || check.Status != "fail" {
		t.Fatalf("newer store_format check = %v", check)
	}
}

func TestDoctorTellsAStoreWithoutRulesFromADamagedOne(t *testing.T) {
	s := testStore(t)
	if check := doctorCheck(s.doctor(), "store"); check.Status != "ok" || !strings.Contains(check.Detail, "no rules yet") {
		t.Errorf("without rules: %+v", check)
	}
	writeStoreMarker(t, s, fmt.Sprintf(`{"format":%d,"written_by":"v2.5.0"}`, CurrentStoreFormat))
	if check := doctorCheck(s.doctor(), "store"); check.Status != "fail" {
		t.Errorf("with its rules lost: %+v", check)
	}
}
