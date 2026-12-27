package preferences

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGenerationRejectsResignedInvalidArtifacts(t *testing.T) {
	for _, kind := range []string{"malformed_yaml", "alias_yaml", "tagged_yaml", "wrong_yaml_version", "wrong_manifest_version", "malformed_manifest", "manifest_path_type", "unsorted_paths", "duplicate_paths", "missing_persona", "persona_digest", "symlink_persona", "symlink_generation", "parent_collision"} {
		t.Run(kind, func(t *testing.T) {
			s := testStore(t)
			next := emptyGeneration()
			next.PersonaFiles["ruby.md"] = generatedHeader + "\n- Ruby guidance.\n"
			if kind == "parent_collision" {
				next.PersonaFiles["ruby.md/nested.md"] = generatedHeader
				if _, err := s.commitGeneration(next); err == nil {
					t.Fatal("completed candidate with file/parent collision published")
				}
				if current, err := s.loadCurrent(); err != nil || current != nil {
					t.Fatal("failed candidate changed current", err)
				}
				return
			}
			id, err := s.commitGeneration(next)
			if err != nil {
				t.Fatal(err)
			}
			dir := s.dataPath("generations", id)
			manifest := readJSONFile(filepath.Join(dir, "manifest.json"))
			write := func(path string, data []byte) {
				t.Helper()
				if err := os.Chmod(path, 0600); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, data, 0600); err != nil {
					t.Fatal(err)
				}
			}
			updateManifest := true
			switch kind {
			case "malformed_yaml", "alias_yaml", "tagged_yaml", "wrong_yaml_version":
				text := map[string]string{"malformed_yaml": "rules: [", "alias_yaml": "schema_version: 1\nrules: &rules [*rules]\n", "tagged_yaml": "schema_version: 1\nrules: !ruby/object []\n", "wrong_yaml_version": "schema_version: 2\nrules: []\n"}[kind]
				write(filepath.Join(dir, "rules.yml"), []byte(text))
				record(manifest["files"])["rules.yml"] = digest(text)
			case "wrong_manifest_version":
				manifest["schema_version"] = 2
			case "malformed_manifest":
				write(filepath.Join(dir, "manifest.json"), []byte("not JSON"))
				updateManifest = false
			case "manifest_path_type":
				manifest["persona_files"] = "core.md"
			case "unsorted_paths":
				manifest["persona_files"] = []string{"ruby.md", "core.md"}
			case "duplicate_paths":
				manifest["persona_files"] = []string{"core.md", "core.md", "ruby.md"}
			case "missing_persona":
				manifest["persona_files"] = []string{"core.md", "missing.md", "ruby.md"}
			case "persona_digest":
				write(filepath.Join(dir, "persona", "ruby.md"), []byte("tampered"))
			case "symlink_persona":
				path := filepath.Join(dir, "persona", "ruby.md")
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(filepath.Join(t.TempDir(), "outside"), path); err != nil {
					t.Skip("symlink privilege unavailable")
				}
			case "symlink_generation":
				outside := filepath.Join(t.TempDir(), "generation")
				if err := os.Rename(dir, outside); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(outside, dir); err != nil {
					t.Skip("symlink privilege unavailable")
				}
				updateManifest = false
			}
			if updateManifest {
				data, err := json.Marshal(manifest)
				if err != nil {
					t.Fatal(err)
				}
				write(filepath.Join(dir, "manifest.json"), data)
			}
			if _, err := s.loadCurrent(); err == nil {
				t.Fatal("invalid generation accepted after checksums were updated")
			}
		})
	}
}

func TestGenerationAuthorityBoundary(t *testing.T) {
	s := testStore(t)
	c := testCatalog(t, s, ruleFixture("repository"))
	next := emptyGeneration()
	next.Rules = c.ruleSet()
	// Even authorized input cannot persist caller-supplied derived counters.
	next.Rules.rules[0]["status"] = "core"
	next.Rules.rules[0]["evidence"] = map[string]any{"explicit_count": 999, "observation_count": 999, "repository_count": 999, "session_count": 999}
	first, err := s.commitGeneration(next)
	if err != nil {
		t.Fatal(err)
	}
	current, err := s.loadCurrent()
	if err != nil || current.Rules.rules[0]["status"] != "candidate" {
		t.Fatal("forged derived counters persisted", err)
	}
	if count, ok := integer(record(current.Rules.rules[0]["evidence"])["observation_count"]); !ok || count != 0 {
		t.Fatal("forged evidence persisted")
	}
	if _, err := s.catalogFromGeneration(&generation{Rules: validatedRuleSet{rules: []rule{ruleFixture("global")}}}); err == nil {
		t.Fatal("untrusted catalog seed accepted")
	}
	for _, kind := range []string{"raw_changed", "foreign_issuer", "unknown_rule_field"} {
		t.Run(kind, func(t *testing.T) {
			next := emptyGeneration()
			next.Rules = current.Rules
			next.Rules.rules = cloneRules(current.Rules.rules)
			switch kind {
			case "raw_changed":
				next.Rules.issuer = nil
				next.Rules.rules[0]["directive"] = "Prefer forged guidance."
			case "foreign_issuer":
				next.Rules.issuer = testStore(t)
				next.Rules.rules[0]["directive"] = "Prefer forged guidance."
			case "unknown_rule_field":
				next.Rules.rules[0]["model_note"] = "not canonical"
			}
			if _, err := s.commitGeneration(next); err == nil {
				t.Fatal("forged generation accepted")
			}
			after, err := s.loadCurrent()
			if err != nil || after.ID != first {
				t.Fatal("rejected commit changed current", err)
			}
		})
	}
	next = emptyGeneration()
	next.Rules = validatedRuleSet{rules: cloneRules(current.Rules.rules)}
	next.Manifest["fixture"] = "raw unchanged round trip"
	if _, err := s.commitGeneration(next); err != nil {
		t.Fatal("unchanged validated rules cannot round trip", err)
	}
	current, err = s.loadCurrent()
	if err != nil {
		t.Fatal(err)
	}
	c, err = s.catalogFromGeneration(current)
	if err != nil {
		t.Fatal(err)
	}
	r, err := confirmRule(c, "rule-1", observationFixture("obs-confirm", "session-one", "alpha-a1b2c3d4e5f6"))
	if err != nil {
		t.Fatal(err)
	}
	issued := c.ruleSet()
	r["directive"] = "Caller mutation"
	next = emptyGeneration()
	next.Rules = issued
	if _, err := s.commitGeneration(next); err != nil {
		t.Fatal("validated catalog action could not commit", err)
	}
}

func TestCurrentGenerationLinkTarget(t *testing.T) {
	id := "gen_" + strings.Repeat("a", 16)
	if !generationIDPattern.MatchString(id) {
		t.Skip("fixture id does not match the generation pattern")
	}
	tests := []struct {
		target string
		ok     bool
	}{
		{"generations/" + id, true},
		{`generations\` + id, true}, // os.Readlink on Windows
		{"generations/../" + id, false},
		{"/abs/generations/" + id, false},
		{"other/" + id, false},
		{"generations/" + id + "/x", false},
	}
	for _, tt := range tests {
		got, ok := currentGenerationID(tt.target)
		if ok != tt.ok || ok && got != id {
			t.Errorf("currentGenerationID(%q) = %q, %v; want ok=%v", tt.target, got, ok, tt.ok)
		}
	}
}

func TestOpenRefusesUnsupportedPlatform(t *testing.T) {
	previous := SupportedPlatform
	SupportedPlatform = false
	t.Cleanup(func() { SupportedPlatform = previous })
	if _, err := Open(Config{Root: t.TempDir()}); !errors.Is(err, ErrUnsupportedPlatform) {
		t.Fatalf("Open on an unsupported platform: %v", err)
	}
}
