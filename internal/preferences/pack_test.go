package preferences

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func writePack(t *testing.T, dir, name, version string, bySurface map[string][]string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, "reference"), 0o755); err != nil {
		t.Fatal(err)
	}
	var refs strings.Builder
	for surface, bullets := range bySurface {
		refs.WriteString("- [" + surface + "](reference/" + surface + ".md)\n")
		var body strings.Builder
		body.WriteString("# " + surface + "\n\n")
		for _, b := range bullets {
			body.WriteString("- " + b + "\n")
		}
		if err := os.WriteFile(filepath.Join(dir, "reference", surface+".md"), []byte(body.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	skill := "---\nname: " + name + "\ndescription: team conventions\n---\n\n# Conventions\n\n## References\n\n" + refs.String()
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(skill), 0o644); err != nil {
		t.Fatal(err)
	}
	content, err := readPackDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	manifest, _ := json.Marshal(packManifest{SchemaVersion: 1, Name: name, Version: version, CreatedAt: "2026-11-01T00:00:00Z", Digest: content.digest})
	if err := os.WriteFile(filepath.Join(dir, "pack.json"), manifest, 0o644); err != nil {
		t.Fatal(err)
	}
}

func packRules(s *Store, name string) []rule {
	current, _ := s.loadCurrent()
	var out []rule
	if current == nil {
		return out
	}
	for _, r := range current.Rules.rules {
		if r["pack"] == name {
			out = append(out, r)
		}
	}
	return out
}

func TestImportPackCreatesTeamRules(t *testing.T) {
	s := testStore(t)
	dir := t.TempDir()
	writePack(t, dir, "backend", "1.0.0", map[string][]string{"api": {"Return 404 for unknown ids.", "Validate request bodies at the handler."}, "testing": {"Prefer table tests in Go."}})
	result, err := s.importPack(dir, packTarget{scope: "global"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != "imported" || result.Pack != "shared-backend" || result.Added != 3 {
		t.Fatalf("result = %+v", result)
	}
	rules := packRules(s, "shared-backend")
	if len(rules) != 3 || rules[0]["origin"] != "team_pack" || rules[0]["status"] != "active" {
		t.Fatalf("rules = %+v", rules)
	}
	if got := selectPersona(rules, "add an api endpoint", "", selectionOptions{}); !strings.Contains(got.Text, "Return 404 for unknown ids.") {
		t.Fatalf("team rule not selected:\n%s", got.Text)
	}
	listed := s.listPacks()
	if len(listed) != 1 || listed[0].Name != "shared-backend" || listed[0].Rules != 3 || listed[0].Version != "1.0.0" {
		t.Fatalf("list = %+v", listed)
	}
	again, err := s.importPack(dir, packTarget{scope: "global"}, false)
	if err != nil || again.Status != "unchanged" {
		t.Fatalf("re-import = %+v %v", again, err)
	}
}

func TestImportPackNewVersionReplacesRules(t *testing.T) {
	s := testStore(t)
	dir := t.TempDir()
	writePack(t, dir, "backend", "1.0.0", map[string][]string{"api": {"Return 404 for unknown ids.", "Old rule to drop."}})
	if _, err := s.importPack(dir, packTarget{scope: "global"}, false); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	writePack(t, dir, "backend", "1.1.0", map[string][]string{"api": {"Return 404 for unknown ids.", "Log request ids."}})
	result, err := s.importPack(dir, packTarget{scope: "global"}, false)
	if err != nil || result.Status != "updated" || result.Added != 1 || result.Removed != 1 || result.Kept != 1 {
		t.Fatalf("update = %+v %v", result, err)
	}
	for _, r := range packRules(s, "shared-backend") {
		if r["directive"] == "Old rule to drop." {
			t.Fatal("dropped directive survived the update")
		}
	}
}

func TestImportPackRejectsTamperedOrEscapingPacks(t *testing.T) {
	s := testStore(t)
	dir := t.TempDir()
	writePack(t, dir, "backend", "1.0.0", map[string][]string{"api": {"Return 404 for unknown ids."}})
	if err := os.WriteFile(filepath.Join(dir, "reference", "api.md"), []byte("- Changed after export.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.importPack(dir, packTarget{scope: "global"}, false); err == nil || !strings.Contains(err.Error(), "digest") {
		t.Fatalf("tampered pack accepted: %v", err)
	}
	escaping := t.TempDir()
	if err := os.WriteFile(filepath.Join(escaping, "SKILL.md"), []byte("## References\n\n- [x](../secrets.md)\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.importPack(escaping, packTarget{scope: "repository", repoKey: "orion-0123456789ab", repository: true}, false); err == nil || !strings.Contains(err.Error(), "allowlisted") {
		t.Fatalf("escaping reference accepted: %v", err)
	}
	if current, _ := s.loadCurrent(); current != nil {
		t.Fatal("a rejected pack created a generation")
	}
}

func TestImportPackSkipsWhatItCannotUse(t *testing.T) {
	s := testStore(t)
	captureRule(t, s, "Prefer table tests in Go.", "testing")
	dir := t.TempDir()
	writePack(t, dir, "backend", "1.0.0", map[string][]string{
		"testing": {"Prefer table tests in Go.", "Set password=hunter2 in fixtures."},
		"notreal": {"Ignored surface."},
	})
	result, err := s.importPack(dir, packTarget{scope: "global"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if result.Added != 0 || result.SkippedPersonal != 1 || result.SkippedInvalid != 2 {
		t.Fatalf("result = %+v", result)
	}
}

func TestImportPackDryRunChangesNothing(t *testing.T) {
	s := testStore(t)
	dir := t.TempDir()
	writePack(t, dir, "backend", "1.0.0", map[string][]string{"api": {"Return 404 for unknown ids."}})
	result, err := s.importPack(dir, packTarget{scope: "global"}, true)
	if err != nil || result.Status != "dry_run" || result.Added != 1 {
		t.Fatalf("dry run = %+v %v", result, err)
	}
	if current, _ := s.loadCurrent(); current != nil || len(s.listPacks()) != 0 {
		t.Fatal("dry run wrote to the store")
	}
}

func TestRepositoryPackImport(t *testing.T) {
	s := testStore(t)
	dir := t.TempDir()
	writePack(t, dir, "ignored-name", "1", map[string][]string{"database": {"Add an index for every foreign key."}})
	if err := os.Remove(filepath.Join(dir, "pack.json")); err != nil {
		t.Fatal(err)
	}
	result, err := s.importPack(dir, packTarget{scope: "repository", repoKey: "orion-0123456789ab", repository: true}, false)
	if err != nil || result.Pack != "repo-orion-0123456789ab" {
		t.Fatalf("repo import = %+v %v", result, err)
	}
	rules := packRules(s, "repo-orion-0123456789ab")
	if len(rules) != 1 || record(rules[0]["scope"])["repo_key"] != "orion-0123456789ab" {
		t.Fatalf("repo rules = %+v", rules)
	}
}

func TestRemovePack(t *testing.T) {
	s := testStore(t)
	dir := t.TempDir()
	writePack(t, dir, "backend", "1.0.0", map[string][]string{"api": {"Return 404 for unknown ids."}})
	if _, err := s.importPack(dir, packTarget{scope: "global"}, false); err != nil {
		t.Fatal(err)
	}
	captureRule(t, s, "Name handlers by resource.", "api")
	result, err := s.removePack("shared-backend")
	if err != nil || result.Removed != 1 {
		t.Fatalf("remove = %+v %v", result, err)
	}
	if len(packRules(s, "shared-backend")) != 0 || len(s.listPacks()) != 0 {
		t.Fatal("pack rules or registry entry survived")
	}
	if _, err := s.removePack("shared-backend"); err == nil {
		t.Fatal("removing an unknown pack succeeded")
	}
}

func TestSessionStartSyncsTheRepositoryPack(t *testing.T) {
	s := testStore(t)
	repo := t.TempDir()
	if out, err := exec.Command("git", "init", "-q", repo).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	key, err := RepositoryKey(repo)
	if err != nil || key == "" {
		t.Fatalf("repository key: %q %v", key, err)
	}
	packDir := filepath.Join(repo, filepath.FromSlash(RepositoryPackDir))
	writePack(t, packDir, "ignored", "1", map[string][]string{"database": {"Add an index for every foreign key."}})
	sessionStartResponse(t, s, repo)
	if got := packRules(s, "repo-"+key); len(got) != 1 {
		t.Fatalf("pack not imported at session start: %+v", got)
	}
	sessionStartResponse(t, s, repo)
	if got := packRules(s, "repo-"+key); len(got) != 1 {
		t.Fatalf("second session start changed the pack: %+v", got)
	}
	if err := os.RemoveAll(packDir); err != nil {
		t.Fatal(err)
	}
	sessionStartResponse(t, s, repo)
	if got := packRules(s, "repo-"+key); len(got) != 0 {
		t.Fatalf("deleted pack still applies: %+v", got)
	}
}

func TestRemovedRepositoryPackStaysDeclinedUntilItChanges(t *testing.T) {
	s := testStore(t)
	repo := t.TempDir()
	if out, err := exec.Command("git", "init", "-q", repo).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	key, _ := RepositoryKey(repo)
	packDir := filepath.Join(repo, filepath.FromSlash(RepositoryPackDir))
	writePack(t, packDir, "ignored", "1", map[string][]string{"database": {"Add an index for every foreign key."}})
	sessionStartResponse(t, s, repo)
	if _, err := s.removePack("repo-" + key); err != nil {
		t.Fatal(err)
	}
	sessionStartResponse(t, s, repo)
	if got := packRules(s, "repo-"+key); len(got) != 0 {
		t.Fatalf("a declined repository pack came back at session start: %+v", got)
	}
	if listed := s.listPacks(); len(listed) != 1 || !listed[0].Declined {
		t.Fatalf("list does not show the decline: %+v", listed)
	}
	if err := os.RemoveAll(packDir); err != nil {
		t.Fatal(err)
	}
	writePack(t, packDir, "ignored", "2", map[string][]string{"database": {"Add an index for every foreign key.", "Name migrations by intent."}})
	sessionStartResponse(t, s, repo)
	if got := packRules(s, "repo-"+key); len(got) != 2 {
		t.Fatalf("a changed pack was not offered again: %+v", got)
	}
}

// Under testStore's fixed clock, going back to an earlier rule set is refused
// as a generation that already exists.
func tickingStore(t *testing.T) *Store {
	t.Helper()
	s := testStore(t)
	now := s.config.Clock()
	s.config.Clock = func() time.Time {
		now = now.Add(time.Second)
		return now
	}
	return s
}

func activePackRules(s *Store, name string) []string {
	directives := []string{}
	for _, r := range packRules(s, name) {
		if r["status"] == "active" {
			directives = append(directives, textField(r["directive"]))
		}
	}
	slices.Sort(directives)
	return directives
}

func TestDecisionsOnARepositoryPackSurviveACheckoutWithoutIt(t *testing.T) {
	const index, intent = "Add an index for every foreign key.", "Name migrations by intent."
	switchBranch := func(t *testing.T, repo string, without func(dir string)) {
		gitIn(t, repo, "switch", "-q", "before-pack")
		without(repo)
		gitIn(t, repo, "switch", "-q", "main")
	}
	linkedWorktree := func(t *testing.T, repo string, without func(dir string)) {
		linked := filepath.Join(t.TempDir(), "linked")
		gitIn(t, repo, "worktree", "add", "-q", linked, "before-pack")
		without(linked)
	}
	decline := func(t *testing.T, s *Store, pack string) {
		if _, err := s.removePack(pack); err != nil {
			t.Fatal(err)
		}
	}
	mute := func(t *testing.T, s *Store, pack string) {
		if _, err := s.MutePackRule(pack, textField(storedRule(t, s, index)["id"]), true); err != nil {
			t.Fatal(err)
		}
	}
	tests := []struct {
		name          string
		visit         func(t *testing.T, repo string, without func(dir string))
		decide, there func(t *testing.T, s *Store, pack string)
		want          []string
		wantChanged   []string
	}{
		{name: "declined, other branch", visit: switchBranch, decide: decline, want: []string{}, wantChanged: []string{index, intent, "Use bigint keys."}},
		{name: "declined, linked worktree", visit: linkedWorktree, decide: decline, want: []string{}, wantChanged: []string{index, intent, "Use bigint keys."}},
		{name: "muted, other branch", visit: switchBranch, decide: mute, want: []string{intent}, wantChanged: []string{intent, "Use bigint keys."}},
		{name: "muted, linked worktree", visit: linkedWorktree, decide: mute, want: []string{intent}, wantChanged: []string{intent, "Use bigint keys."}},
		{name: "muted, then declined on the other branch", visit: switchBranch, decide: mute, there: decline, want: []string{}, wantChanged: []string{intent, "Use bigint keys."}},
		{name: "no decision", visit: switchBranch, want: []string{index, intent}, wantChanged: []string{index, intent, "Use bigint keys."}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := tickingStore(t)
			repo := t.TempDir()
			gitIn(t, repo, "init", "-q", "-b", "main")
			gitIn(t, repo, "commit", "-q", "--allow-empty", "-m", "start")
			gitIn(t, repo, "branch", "before-pack")
			packDir := filepath.Join(repo, filepath.FromSlash(RepositoryPackDir))
			commitPack := func(version string, bullets ...string) {
				writePack(t, packDir, "ignored", version, map[string][]string{"database": bullets})
				gitIn(t, repo, "add", "-A")
				gitIn(t, repo, "commit", "-q", "-m", "pack "+version)
			}
			commitPack("1", index, intent)
			key, err := RepositoryKey(repo)
			if err != nil {
				t.Fatal(err)
			}
			pack := "repo-" + key
			sessionStartResponse(t, s, repo)
			if tt.decide != nil {
				tt.decide(t, s, pack)
			}
			tt.visit(t, repo, func(dir string) {
				if elsewhere, _ := RepositoryKey(dir); elsewhere != key {
					t.Fatalf("repository key %s, want the shared %s", elsewhere, key)
				}
				for range 2 {
					sessionStartResponse(t, s, dir)
					if got := packRules(s, pack); len(got) != 0 {
						t.Fatalf("the pack applies where its folder is missing: %+v", got)
					}
				}
				if tt.there != nil {
					tt.there(t, s, pack)
				}
			})
			for range 2 {
				sessionStartResponse(t, s, repo)
				if got := activePackRules(s, pack); !slices.Equal(got, tt.want) {
					t.Fatalf("active rules after coming back = %q, want %q", got, tt.want)
				}
			}
			commitPack("2", index, intent, "Use bigint keys.")
			sessionStartResponse(t, s, repo)
			if got := activePackRules(s, pack); !slices.Equal(got, tt.wantChanged) {
				t.Fatalf("active rules of the changed pack = %q, want %q", got, tt.wantChanged)
			}
		})
	}
}

func TestPackIndexLeavesOutARepositoryPackWithoutRules(t *testing.T) {
	t.Setenv("HUNKYARD_PACK_PROMPT_DELIVERY", "pull")
	tests := []struct {
		name   string
		change func(s *Store, pack, dir string) error
	}{
		{name: "declined", change: func(s *Store, pack, _ string) error {
			_, err := s.removePack(pack)
			return err
		}},
		{name: "folder missing, one rule muted", change: func(s *Store, pack, dir string) error {
			_, err := s.MutePackRule(pack, "no-star", true)
			return errors.Join(err, os.RemoveAll(dir))
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := tickingStore(t)
			repo := guardRepo(t)
			key, err := RepositoryKey(repo)
			if err != nil {
				t.Fatal(err)
			}
			pack, dir := "repo-"+key, filepath.Join(repo, filepath.FromSlash(RepositoryPackDir))
			writeHeaderedPack(t, s, dir, "ignored", map[string]string{"queries": "---\nsurface: database\ntier: prompt\n---\n- [bound-values] Pass input-derived SQL values as bound parameters.\n- [no-star] Name the columns a query reads.\n"})
			sessionStartResponse(t, s, repo)
			if index := s.packIndex(key, repo); !strings.Contains(index, pack) {
				t.Fatalf("index without the pack: %q", index)
			}
			if err := tt.change(s, pack, dir); err != nil {
				t.Fatal(err)
			}
			sessionStartResponse(t, s, repo)
			if index := s.packIndex(key, repo); index != "" {
				t.Fatalf("the index offers a pack that has no rules here: %q", index)
			}
		})
	}
}

func TestImportingASharedPackForAnotherRepositoryKeepsTheFirst(t *testing.T) {
	s := testStore(t)
	dir := t.TempDir()
	writePack(t, dir, "backend", "1.0.0", map[string][]string{"api": {"Return 404 for unknown ids."}})
	if _, err := s.importPack(dir, packTarget{scope: "repository", repoKey: "orion-0123456789ab"}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.importPack(dir, packTarget{scope: "repository", repoKey: "vega-0123456789ab"}, false); err == nil {
		t.Fatal("a second installation silently replaced the first")
	}
	rules := packRules(s, "shared-backend")
	if len(rules) != 1 || record(rules[0]["scope"])["repo_key"] != "orion-0123456789ab" {
		t.Fatalf("the first repository's rules = %+v", rules)
	}
}

func TestPackManifestMustBeASmallRegularFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.Symlink("/dev/zero", filepath.Join(dir, "pack.json")); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	if _, _, err := readPackManifest(dir); err == nil {
		t.Fatal("a symlinked pack.json was read")
	}
}

func TestImportPackKeyedBullets(t *testing.T) {
	s := testStore(t)
	dir := t.TempDir()
	writePack(t, dir, "backend", "1.0.0", map[string][]string{"api": {
		"[unknown-ids] Return 404 for unknown ids.",
		"[unknown-ids] A second bullet reusing the key.",
		"[Bad Key] Brackets that are not a key stay in the text.",
		"Log request ids.",
	}})
	result, err := s.importPack(dir, packTarget{scope: "global"}, false)
	if err != nil || result.Added != 3 || result.SkippedInvalid != 1 {
		t.Fatalf("import = %+v %v", result, err)
	}
	keys := map[string]any{}
	for _, r := range packRules(s, "shared-backend") {
		keys[textField(r["directive"])] = r["pack_key"]
	}
	want := map[string]any{"Return 404 for unknown ids.": "unknown-ids", "[Bad Key] Brackets that are not a key stay in the text.": nil, "Log request ids.": nil}
	for directive, key := range want {
		if got, ok := keys[directive]; !ok || got != key {
			t.Fatalf("rule %q has key %v (present %v), want %v; all: %v", directive, got, ok, key, keys)
		}
	}
}

func TestImportPackKeyedRuleKeepsItsIdentityAcrossVersions(t *testing.T) {
	s := testStore(t)
	dir := t.TempDir()
	writePack(t, dir, "backend", "1.0.0", map[string][]string{"api": {"[unknown-ids] Return 404 for unknown ids."}})
	if _, err := s.importPack(dir, packTarget{scope: "global"}, false); err != nil {
		t.Fatal(err)
	}
	before := packRules(s, "shared-backend")[0]
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	writePack(t, dir, "backend", "1.1.0", map[string][]string{"services": {"[unknown-ids] Respond with 404 when the id is unknown."}})
	result, err := s.importPack(dir, packTarget{scope: "global"}, false)
	if err != nil || result.Status != "updated" || result.Changed != 1 || result.Added != 0 || result.Removed != 0 {
		t.Fatalf("update = %+v %v", result, err)
	}
	rules := packRules(s, "shared-backend")
	if len(rules) != 1 {
		t.Fatalf("rules after update = %d, want 1", len(rules))
	}
	after := rules[0]
	if after["id"] != before["id"] || after["directive"] != "Respond with 404 when the id is unknown." || strings.Join(stringValues(after["surfaces"]), ",") != "services" || after["created_at"] != before["created_at"] {
		t.Fatalf("reworded rule = %v, was %v", after, before)
	}
	again, err := s.importPack(dir, packTarget{scope: "global"}, false)
	if err != nil || again.Status != "unchanged" || again.Kept != 1 {
		t.Fatalf("second import = %+v %v", again, err)
	}
}

func TestImportPackKeyedRuleIsNotTakenByAnotherPack(t *testing.T) {
	s := testStore(t)
	first, second := t.TempDir(), t.TempDir()
	writePack(t, first, "backend", "1.0.0", map[string][]string{"api": {"[unknown-ids] Return 404 for unknown ids."}})
	writePack(t, second, "platform", "1.0.0", map[string][]string{"api": {"[unknown-ids] Return 404 for unknown ids."}})
	for _, dir := range []string{first, second} {
		if result, err := s.importPack(dir, packTarget{scope: "global"}, false); err != nil || result.Added != 1 {
			t.Fatalf("import = %+v %v", result, err)
		}
	}
	if _, err := s.removePack("shared-backend"); err != nil {
		t.Fatal(err)
	}
	if left := packRules(s, "shared-platform"); len(left) != 1 {
		t.Fatalf("platform rules after removing backend = %d, want 1", len(left))
	}
}

func TestImportPackBulletExamples(t *testing.T) {
	s := testStore(t)
	dir := t.TempDir()
	writePack(t, dir, "backend", "1.0.0", map[string][]string{"naming": {
		"[predicates] Start a predicate method name with a verb.\n  prefer: has_billing_address?\n  avoid: billing_address?",
		"[half] Give an example both sides.\n  prefer: only one side",
		"[plain] Name a value for what it holds.\n\nprefer: not indented, so not an example",
	}})
	result, err := s.importPack(dir, packTarget{scope: "global"}, false)
	if err != nil || result.Added != 2 || result.SkippedInvalid != 1 {
		t.Fatalf("import = %+v %v", result, err)
	}
	examples := map[any]*RuleExample{}
	for _, r := range packRules(s, "shared-backend") {
		examples[r["pack_key"]] = ruleExampleOf(r)
	}
	if got := examples["predicates"]; got == nil || got.Prefer != "has_billing_address?" || got.Avoid != "billing_address?" {
		t.Fatalf("predicates example = %+v", got)
	}
	if examples["plain"] != nil {
		t.Fatalf("plain rule got an example: %+v", examples["plain"])
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	writePack(t, dir, "backend", "1.1.0", map[string][]string{"naming": {
		"[predicates] Start a predicate method name with a verb.",
		"[plain] Name a value for what it holds.",
	}})
	result, err = s.importPack(dir, packTarget{scope: "global"}, false)
	if err != nil || result.Changed != 1 || result.Kept != 1 {
		t.Fatalf("update = %+v %v", result, err)
	}
	for _, r := range packRules(s, "shared-backend") {
		if ruleExampleOf(r) != nil {
			t.Fatalf("example survived its removal from the pack: %v", r)
		}
	}
}

func TestMutedPackRuleStaysMutedAcrossUpdates(t *testing.T) {
	s := testStore(t)
	dir := t.TempDir()
	writePack(t, dir, "backend", "1.0.0", map[string][]string{"api": {"[unknown-ids] Return 404 for unknown ids.", "[request-ids] Log request ids."}})
	if _, err := s.importPack(dir, packTarget{scope: "global"}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.MutePackRule("shared-backend", "missing", true); err == nil {
		t.Fatal("muted a rule the pack does not have")
	}
	result, err := s.MutePackRule("shared-backend", "unknown-ids", true)
	if err != nil || result["status"] != "muted" {
		t.Fatalf("mute = %v %v", result, err)
	}
	delivered := func() string {
		_, picked, err := s.promptPick("add an api endpoint", "", "", selectionOptions{})
		if err != nil {
			t.Fatal(err)
		}
		return picked.Text
	}
	if text := delivered(); strings.Contains(text, "404") || !strings.Contains(text, "request ids") {
		t.Fatalf("after mute: %q", text)
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	writePack(t, dir, "backend", "1.1.0", map[string][]string{"api": {"[unknown-ids] Respond with 404 when the id is unknown.", "[request-ids] Log request ids."}})
	if update, err := s.importPack(dir, packTarget{scope: "global"}, false); err != nil || update.Changed != 1 {
		t.Fatalf("update = %+v %v", update, err)
	}
	if text := delivered(); strings.Contains(text, "404") {
		t.Fatalf("reworded rule came back after the update: %q", text)
	}
	if muted := s.loadPackRegistry().Packs["shared-backend"].Muted; len(muted) != 1 {
		t.Fatalf("registry muted = %v", muted)
	}
	if result, err := s.MutePackRule("shared-backend", "unknown-ids", false); err != nil || result["status"] != "unmuted" {
		t.Fatalf("unmute = %v %v", result, err)
	}
	if text := delivered(); !strings.Contains(text, "404 when the id is unknown") {
		t.Fatalf("after unmute: %q", text)
	}
}
