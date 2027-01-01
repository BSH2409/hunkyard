package preferences

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	command := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false"}, args...)...)
	out, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func packRepository(t *testing.T, s *Store) string {
	t.Helper()
	repo := t.TempDir()
	gitIn(t, repo, "init", "-q", "-b", "main")
	writeHeaderedPack(t, s, filepath.Join(repo, "packs", "tidy"), "tidy", map[string]string{
		"go": "---\nsurface: formatting\ntier: edit\nlanguages: go\n---\n- [group-methods] Keep the methods of one Go receiver type together.\n- [place-constructor] Place a constructor after its type.\n",
	})
	writeHeaderedPack(t, s, filepath.Join(repo, "packs", "naming"), "naming", map[string]string{"naming": "- [domain-terms] Name a value with the domain's term.\n"})
	kit, _ := json.Marshal(kitManifest{SchemaVersion: 1, Name: "craft", Version: "1.0.0", Title: "The Craftsman", Packs: []kitPack{
		{Name: "tidy", Source: "packs/tidy"}, {Name: "naming", Source: "packs/naming", Optional: true},
	}})
	if err := os.MkdirAll(filepath.Join(repo, "kits"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "kits", "craft.json"), kit, 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, repo, "add", "-A")
	gitIn(t, repo, "commit", "-q", "-m", "packs")
	return repo
}

func TestParsePackSource(t *testing.T) {
	cases := map[string]packSource{
		"https://example.test/acme/packs.git":                 {Git: "https://example.test/acme/packs.git"},
		"https://example.test/acme/packs.git#v1.2.0":          {Git: "https://example.test/acme/packs.git", Ref: "v1.2.0"},
		"https://example.test/acme/packs.git#main//packs/go":  {Git: "https://example.test/acme/packs.git", Ref: "main", Subdir: "packs/go"},
		"git@example.test:acme/packs.git//packs/go":           {Git: "git@example.test:acme/packs.git", Subdir: "packs/go"},
		"https://example.test/acme/packs.git#main//../../etc": {Git: "https://example.test/acme/packs.git", Ref: "main", Subdir: "etc"},
	}
	for text, want := range cases {
		if got, err := parsePackSource(text); err != nil || got != want {
			t.Errorf("parsePackSource(%q) = %+v %v, want %+v", text, got, err, want)
		}
	}
	for _, bad := range []string{"", "--upload-pack=x", "https://example.test/a.git#--x"} {
		if _, err := parsePackSource(bad); err == nil {
			t.Errorf("source %q accepted", bad)
		}
	}
}

func TestInstallPackFromGitPinsTheCommitAndUpdates(t *testing.T) {
	s := testStore(t)
	repo := packRepository(t, s)
	source := packSource{Git: repo + "/.git", Subdir: "packs/tidy"}

	preview, err := s.installPack(source, nil, false)
	if err != nil || preview["status"] != "preview" || preview["added"] != 2 || len(packRules(s, "shared-tidy")) != 0 {
		t.Fatalf("preview = %v %v", preview, err)
	}
	if _, err := s.installPack(source, nil, true); err != nil {
		t.Fatal(err)
	}
	entry := s.loadPackRegistry().Packs["shared-tidy"]
	if entry.Source == nil || entry.Source.Commit != gitIn(t, repo, "rev-parse", "HEAD") || len(packRules(s, "shared-tidy")) != 2 {
		t.Fatalf("installed entry = %+v", entry)
	}
	if _, err := os.Stat(s.dataPath("packs", "tidy", "reference", "go.md")); err != nil {
		t.Fatalf("store copy missing: %v", err)
	}
	if _, err := s.MutePackRule("shared-tidy", "place-constructor", true); err != nil {
		t.Fatal(err)
	}

	writeHeaderedPack(t, s, filepath.Join(repo, "packs", "tidy"), "tidy", map[string]string{
		"go": "---\nsurface: formatting\ntier: edit\nlanguages: go\n---\n- [group-methods] Keep each receiver type's methods together.\n- [place-constructor] Place a constructor after its type.\n- [group-vars] Group related package variables.\n",
	})
	gitIn(t, repo, "commit", "-q", "-am", "tidy 1.1")
	updates, err := s.updatePacks(nil, false)
	if err != nil || len(updates) != 1 || updates[0]["changed"] != 1 || updates[0]["added"] != 1 || len(packRules(s, "shared-tidy")) != 2 {
		t.Fatalf("update preview = %v %v", updates, err)
	}
	if _, err := s.updatePacks([]string{"shared-tidy"}, true); err != nil {
		t.Fatal(err)
	}
	entry = s.loadPackRegistry().Packs["shared-tidy"]
	if entry.Source.Commit != gitIn(t, repo, "rev-parse", "HEAD") || len(entry.Muted) != 1 || len(packRules(s, "shared-tidy")) != 3 {
		t.Fatalf("updated entry = %+v", entry)
	}

	later := s.config.Clock().Add(time.Minute)
	s.config.Clock = func() time.Time { return later }
	if _, err := s.SetPackEnabled("shared-tidy", false); err != nil {
		t.Fatal(err)
	}
	if left := packRules(s, "shared-tidy"); len(left) != 0 {
		t.Fatalf("disabled pack still has %d rules", len(left))
	}
	if _, err := s.SetPackEnabled("shared-tidy", true); err != nil {
		t.Fatal(err)
	}
	muted := 0
	for _, r := range packRules(s, "shared-tidy") {
		if r["status"] == "superseded" {
			muted++
		}
	}
	if entry := s.loadPackRegistry().Packs["shared-tidy"]; entry.Disabled || entry.Source == nil || muted != 1 || len(packRules(s, "shared-tidy")) != 3 {
		t.Fatalf("enabled entry = %+v with %d muted rules", entry, muted)
	}
	if _, err := s.removePack("shared-tidy"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(s.dataPath("packs", "tidy")); !os.IsNotExist(err) {
		t.Fatalf("store copy left after remove: %v", err)
	}
}

func TestKitInstallsItsPacksAndRemovesThem(t *testing.T) {
	s := testStore(t)
	repo := packRepository(t, s)
	source := packSource{Git: repo + "/.git"}
	preview, err := s.installKit(source, "kits/craft.json", nil, nil, false)
	if err != nil || preview["status"] != "preview" || len(s.loadPackRegistry().Packs) != 0 {
		t.Fatalf("preview = %v %v", preview, err)
	}
	result, err := s.installKit(source, "kits/craft.json", nil, nil, true)
	if err != nil || result["status"] != "installed" {
		t.Fatalf("install = %v %v", result, err)
	}
	registry := s.loadPackRegistry()
	if _, tidy := registry.Packs["shared-tidy"]; !tidy || len(registry.Packs) != 1 || registry.Kits["craft"].Title != "The Craftsman" {
		t.Fatalf("registry after install = %+v", registry)
	}
	if got := registry.Packs["shared-tidy"].Source; got == nil || got.Subdir != "packs/tidy" || got.Commit == "" {
		t.Fatalf("kit pack source = %+v", got)
	}
	if _, err := s.installKit(source, "kits/craft.json", []string{"*"}, nil, true); err != nil {
		t.Fatal(err)
	}
	if len(s.loadPackRegistry().Packs) != 2 {
		t.Fatal("optional pack not installed with *")
	}
	if _, err := s.installKit(source, "../outside.json", nil, nil, false); err == nil {
		t.Fatal("kit file outside the source accepted")
	}
	removed, err := s.removeKit("craft")
	if err != nil || len(s.loadPackRegistry().Packs) != 0 || len(s.loadPackRegistry().Kits) != 0 {
		t.Fatalf("remove = %v %v, registry %+v", removed, err, s.loadPackRegistry())
	}
}

func TestInventoryNamesEachRulesPack(t *testing.T) {
	s := testStore(t)
	repo := packRepository(t, s)
	manifestPath := filepath.Join(repo, "packs", "tidy", "pack.json")
	var manifest packManifest
	data, _ := os.ReadFile(manifestPath)
	_ = json.Unmarshal(data, &manifest)
	manifest.Title, manifest.Emoji = "OCD", "📐"
	data, _ = json.Marshal(manifest)
	if err := os.WriteFile(manifestPath, data, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.installPack(packSource{Path: filepath.Join(repo, "packs", "tidy")}, []packReach{{Remote: "github.com/acme/*"}}, true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.MutePackRule("shared-tidy", "place-constructor", true); err != nil {
		t.Fatal(err)
	}
	inventory, err := s.Inventory("")
	if err != nil {
		t.Fatal(err)
	}
	if len(inventory.Packs) != 1 || inventory.Packs[0].Title != "OCD" || inventory.Packs[0].Muted != 1 || inventory.Packs[0].Rules != 1 || len(inventory.Packs[0].Reach) != 1 {
		t.Fatalf("inventory packs = %+v", inventory.Packs)
	}
	muted := 0
	for _, r := range inventory.Rules {
		if r.Pack != "shared-tidy" || r.PackTitle != "📐 OCD" || r.PackKey == "" {
			t.Fatalf("inventory rule = %+v", r)
		}
		if r.IsMuted {
			muted++
		}
	}
	if len(inventory.Rules) != 2 || muted != 1 {
		t.Fatalf("inventory rules = %+v, muted %d", inventory.Rules, muted)
	}
}

func commitTidyWithOneMoreRule(t *testing.T, s *Store, repo string) {
	t.Helper()
	writeHeaderedPack(t, s, filepath.Join(repo, "packs", "tidy"), "tidy", map[string]string{
		"go": "---\nsurface: formatting\ntier: edit\nlanguages: go\n---\n- [group-methods] Keep the methods of one Go receiver type together.\n- [place-constructor] Place a constructor after its type.\n- [group-vars] Group related package variables.\n",
	})
	gitIn(t, repo, "commit", "-q", "-am", "tidy 1.1")
}

func TestUpdatingPacksFetchesEachRepositoryOnce(t *testing.T) {
	s := testStore(t)
	repo := packRepository(t, s)
	for _, pack := range []string{"tidy", "naming"} {
		if _, err := s.installPack(packSource{Git: repo + "/.git", Subdir: "packs/" + pack}, nil, true); err != nil {
			t.Fatal(err)
		}
	}
	trace := filepath.Join(t.TempDir(), "trace")
	t.Setenv("GIT_TRACE", trace)
	if updates, err := s.updatePacks(nil, false); err != nil || len(updates) != 2 {
		t.Fatalf("updates = %v %v", updates, err)
	}
	ran, err := os.ReadFile(trace)
	if clones := strings.Count(string(ran), "git clone"); err != nil || clones != 1 {
		t.Fatalf("cloned %d times, %v", clones, err)
	}
}

func TestPackUpdatesLooksOnceADayAndForgetsInstalledOnes(t *testing.T) {
	s := testStore(t)
	now := s.config.Clock()
	s.config.Clock = func() time.Time { return now }
	if found, err := s.CheckPackUpdates(); err != nil || len(found) != 0 {
		t.Fatalf("without packs: %v %v", found, err)
	}
	repo := packRepository(t, s)
	for _, pack := range []string{"tidy", "naming"} {
		if _, err := s.installPack(packSource{Git: repo + "/.git", Subdir: "packs/" + pack}, nil, true); err != nil {
			t.Fatal(err)
		}
	}
	gone := t.TempDir()
	writeHeaderedPack(t, s, filepath.Join(gone, "pack"), "gone", map[string]string{"go": "- [a-rule] Keep one rule here.\n"})
	if _, err := s.installPack(packSource{Path: filepath.Join(gone, "pack")}, nil, true); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(gone, "pack")); err != nil {
		t.Fatal(err)
	}
	if found, err := s.CheckPackUpdates(); err != nil || len(found) != 0 {
		t.Fatalf("when current: %v %v", found, err)
	}
	commitTidyWithOneMoreRule(t, s, repo)
	if found, _ := s.CheckPackUpdates(); len(found) != 0 {
		t.Fatalf("looked again the same day: %v", found)
	}
	now = now.Add(25 * time.Hour)
	found, err := s.CheckPackUpdates()
	if err != nil || len(found) != 1 || found[0].Pack != "shared-tidy" || found[0].Added != 1 || found[0].Changed != 0 || found[0].Removed != 0 {
		t.Fatalf("the next day: %+v %v", found, err)
	}
	if _, err := s.updatePacks([]string{"shared-tidy"}, true); err != nil {
		t.Fatal(err)
	}
	if found, err := s.CheckPackUpdates(); err != nil || len(found) != 0 {
		t.Fatalf("after installing it: %v %v", found, err)
	}
}
