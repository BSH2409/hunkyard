package preferences

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGenerationCache(t *testing.T) {
	s := testStore(t)
	dir := t.TempDir()
	writePack(t, dir, "backend", "1.0.0", map[string][]string{"api": {"[unknown-ids] Return 404 for unknown ids."}})
	if _, err := s.importPack(dir, packTarget{scope: "global"}, false); err != nil {
		t.Fatal(err)
	}
	first, err := s.loadCurrent()
	if err != nil {
		t.Fatal(err)
	}
	cachePath := s.generationCachePath(first.ID)
	if _, err := os.Stat(cachePath); err != nil {
		t.Fatalf("no cache after a full load: %v", err)
	}
	cached, err := s.loadCurrent()
	if err != nil || !canonicalEqual(cached.Rules.rules, first.Rules.rules) || !canonicalEqual(cached.Manifest, first.Manifest) {
		t.Fatalf("cached generation differs: %v", err)
	}

	// A changed generation file no longer matches the cache's fingerprint,
	// so the load falls back to the full check, which refuses it.
	rulesFile := filepath.Join(s.dataPath("generations", first.ID), "rules.yml")
	data, err := os.ReadFile(rulesFile)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(rulesFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(rulesFile, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(rulesFile, []byte(strings.Replace(string(data), "Return 404", "Return 500", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.loadCurrent(); err == nil {
		t.Fatal("a tampered generation loaded from the cache")
	}
	if err := os.WriteFile(rulesFile, data, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(rulesFile, info.Mode().Perm()); err != nil {
		t.Fatal(err)
	}

	// A new generation replaces the old cache.
	writePack(t, dir, "backend", "1.1.0", map[string][]string{"api": {"[unknown-ids] Return 404 for unknown ids.", "[request-ids] Log request ids."}})
	if _, err := s.importPack(dir, packTarget{scope: "global"}, false); err != nil {
		t.Fatal(err)
	}
	next, err := s.loadCurrent()
	if err != nil || next.ID == first.ID {
		t.Fatalf("next generation = %v %v", next, err)
	}
	if _, err := os.Stat(cachePath); !os.IsNotExist(err) {
		t.Fatalf("the old generation's cache was kept: %v", err)
	}
	if _, err := os.Stat(s.generationCachePath(next.ID)); err != nil {
		t.Fatalf("no cache for the new generation: %v", err)
	}
}
