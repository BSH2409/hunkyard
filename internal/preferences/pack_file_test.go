package preferences

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// writeHeaderedPack lays out a pack whose reference files are given whole,
// header included, and seals it.
func writeHeaderedPack(t *testing.T, s *Store, dir, name string, files map[string]string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, "reference"), 0o755); err != nil {
		t.Fatal(err)
	}
	var refs strings.Builder
	for file, body := range files {
		refs.WriteString("- [" + file + "](reference/" + file + ".md)\n")
		if err := os.WriteFile(filepath.Join(dir, "reference", file+".md"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("# "+name+"\n\n## References\n\n"+refs.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.sealPack(dir, name, "1.0.0", ""); err != nil {
		t.Fatal(err)
	}
}

func TestParsePackFile(t *testing.T) {
	cases := []struct {
		name, text string
		want       packFile
		fails      bool
	}{
		{name: "reference/naming.md", text: "- A rule.\n", want: packFile{Name: "reference/naming.md", Surface: "naming"}},
		{name: "reference/ruby-order.md", text: "---\nsurface: formatting\ntier: edit\nlanguages: ruby, go\npaths: app/**, *.rake\n---\n- A rule.\n",
			want: packFile{Name: "reference/ruby-order.md", Surface: "formatting", Tier: "edit", Languages: []string{"go", "ruby"}, Paths: []string{"*.rake", "app/**"}}},
		{name: "reference/core.md", text: "---\nsurface: conduct\ntier: core\nlanguages: all\n---\n", want: packFile{Name: "reference/core.md", Surface: "conduct", Tier: "core"}},
		{name: "reference/x.md", text: "---\nsurface: conduct\n---\n", want: packFile{Name: "reference/x.md", Surface: "conduct", Tier: "prompt"}},
		{name: "reference/x.md", text: "---\nsurface: nowhere\n---\n", fails: true},
		{name: "reference/x.md", text: "---\nsurface: conduct\ntier: sometimes\n---\n", fails: true},
		{name: "reference/x.md", text: "---\nsurface: conduct\nregex: .*\n---\n", fails: true},
		{name: "reference/x.md", text: "---\nsurface: conduct\npaths: ../secrets/**\n---\n", fails: true},
		{name: "reference/x.md", text: "---\nsurface: conduct\nlanguages: Ruby On Rails\n---\n", fails: true},
	}
	for _, c := range cases {
		got, _, err := parsePackFile(c.name, c.text)
		if c.fails {
			if err == nil {
				t.Errorf("%q accepted", c.text)
			}
			continue
		}
		if err != nil || got.Surface != c.want.Surface || got.Tier != c.want.Tier || !slices.Equal(got.Languages, c.want.Languages) || !slices.Equal(got.Paths, c.want.Paths) {
			t.Errorf("%q = %+v %v, want %+v", c.text, got, err, c.want)
		}
	}
}

func TestPackFileAppliesToEdit(t *testing.T) {
	ruby := packFile{Languages: []string{"ruby"}}
	migrations := packFile{Languages: []string{"ruby"}, Paths: []string{"db/migrate/**"}}
	anywhere := packFile{}
	cases := []struct {
		file packFile
		path string
		want bool
	}{
		{ruby, "app/models/invoice.rb", true}, {ruby, "Gemfile", true}, {ruby, "internal/server/server.go", false}, {ruby, "README.md", false},
		{migrations, "db/migrate/001_create_invoices.rb", true}, {migrations, "app/models/invoice.rb", false},
		{anywhere, "internal/server/server.go", true}, {anywhere, "notes.txt", true},
	}
	for _, c := range cases {
		if got := c.file.appliesToEdit(c.path, matchGuardPattern); got != c.want {
			t.Errorf("%+v applies to %s = %v, want %v", c.file, c.path, got, c.want)
		}
	}
}

func TestImportPackRecordsFileDeclarations(t *testing.T) {
	s := testStore(t)
	dir := t.TempDir()
	writeHeaderedPack(t, s, dir, "tidy", map[string]string{
		"ruby":   "---\nsurface: formatting\ntier: edit\nlanguages: ruby\n---\n- [tabs] Indent Ruby files with tabs.\n- [rockets] Align the rockets of a multiline hash.\n",
		"core":   "---\nsurface: conduct\ntier: core\n---\n- [commit-on-request] Create commits only when the user asks.\n",
		"naming": "- [domain-terms] Name a value with the domain's term.\n",
	})
	if _, err := s.importPack(dir, packTarget{scope: "global"}, false); err != nil {
		t.Fatal(err)
	}
	entry := s.loadPackRegistry().Packs["shared-tidy"]
	byName := map[string]packFile{}
	for _, f := range entry.Files {
		byName[f.Name] = f
	}
	ruby := byName["reference/ruby.md"]
	if ruby.Surface != "formatting" || ruby.Tier != "edit" || !slices.Equal(ruby.Languages, []string{"ruby"}) ||
		!slices.Equal(ruby.Rules, []string{packRuleID("shared-tidy", "tabs"), packRuleID("shared-tidy", "rockets")}) {
		t.Fatalf("ruby file = %+v", ruby)
	}
	if legacy := byName["reference/naming.md"]; legacy.Surface != "naming" || legacy.Tier != "" || len(legacy.Rules) != 1 {
		t.Fatalf("file without a header = %+v", legacy)
	}
	for _, r := range packRules(s, "shared-tidy") {
		if r["pack_key"] == "tabs" && strings.Join(stringValues(r["surfaces"]), ",") != "formatting" {
			t.Fatalf("rule surface = %v, want the header's", r["surfaces"])
		}
	}
}

func TestPackCoreRulesAreLimited(t *testing.T) {
	s := testStore(t)
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "reference"), 0o755); err != nil {
		t.Fatal(err)
	}
	core := "---\nsurface: conduct\ntier: core\n---\n- [a] Do the first thing.\n- [b] Do the second thing.\n- [c] Do the third thing.\n- [d] Do the fourth thing.\n"
	for name, body := range map[string]string{"SKILL.md": "## References\n\n- [core](reference/core.md)\n", "reference/core.md": core} {
		if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(name)), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.sealPack(dir, "conduct", "1.0.0", ""); err == nil || !strings.Contains(err.Error(), "core rules") {
		t.Fatalf("four core rules sealed: %v", err)
	}
}

func TestSealKeepsPackPresentation(t *testing.T) {
	s := testStore(t)
	dir := t.TempDir()
	writeHeaderedPack(t, s, dir, "tidy", map[string]string{"naming": "- [domain-terms] Name a value with the domain's term.\n"})
	path := filepath.Join(dir, "pack.json")
	var manifest packManifest
	data, _ := os.ReadFile(path)
	if err := json.Unmarshal(data, &manifest); err != nil {
		t.Fatal(err)
	}
	manifest.Title, manifest.Emoji, manifest.Lines = "OCD", "📐", json.RawMessage(`["OCD alert! {n} spaces failed inspection"]`)
	data, _ = json.Marshal(manifest)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.importPack(dir, packTarget{scope: "global"}, true); err != nil {
		t.Fatalf("a published pack with lines does not import: %v", err)
	}
	if _, err := s.sealPack(dir, "tidy", "1.0.1", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.importPack(dir, packTarget{scope: "global"}, false); err != nil {
		t.Fatal(err)
	}
	entry := s.loadPackRegistry().Packs["shared-tidy"]
	if entry.Title != "OCD" || entry.Emoji != "📐" || entry.Version != "1.0.1" {
		t.Fatalf("registry entry = %+v", entry)
	}
	manifest.Title = strings.Repeat("x", 41)
	data, _ = json.Marshal(manifest)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.importPack(dir, packTarget{scope: "global"}, true); err == nil {
		t.Fatal("overlong title accepted")
	}
}

func TestPackTiersDecideWhenRulesLoad(t *testing.T) {
	// Prompt-time pack rules are pushed here so the prompt shows them.
	t.Setenv("HUNKYARD_PACK_PROMPT_DELIVERY", "push")
	s := testStore(t)
	dir := t.TempDir()
	writeHeaderedPack(t, s, dir, "conduct", map[string]string{
		"core":   "---\nsurface: conduct\ntier: core\n---\n- [commit-on-request] Create commits only when the user asks.\n",
		"edit":   "---\nsurface: database\ntier: edit\npaths: db/migrate/**\n---\n- [batch-backfills] Commit a large backfill in bounded batches.\n",
		"prompt": "---\nsurface: database\ntier: prompt\n---\n- [bound-values] Pass input-derived SQL values as bound parameters.\n",
	})
	if _, err := s.importPack(dir, packTarget{scope: "global"}, false); err != nil {
		t.Fatal(err)
	}
	current, err := s.loadCurrent()
	if err != nil {
		t.Fatal(err)
	}
	core := selectCore(current.Rules.rules, "")
	if !strings.Contains(core.Text, "Create commits only") || strings.Contains(core.Text, "backfill") || strings.Contains(core.Text, "bound parameters") {
		t.Fatalf("session start text = %q", core.Text)
	}
	_, prompt, err := s.promptPick("add a database migration for invoices", "", "", selectionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(prompt.Text, "bound parameters") || strings.Contains(prompt.Text, "backfill") {
		t.Fatalf("prompt text = %q", prompt.Text)
	}
	if err := os.WriteFile(filepath.Join(dir, "reference", "core.md"), []byte("---\nsurface: conduct\ntier: prompt\n---\n- [commit-on-request] Create commits only when the user asks.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.sealPack(dir, "conduct", "1.1.0", ""); err != nil {
		t.Fatal(err)
	}
	if result, err := s.importPack(dir, packTarget{scope: "global"}, false); err != nil || result.Changed != 1 {
		t.Fatalf("tier change = %+v %v", result, err)
	}
	current, _ = s.loadCurrent()
	if core := selectCore(current.Rules.rules, ""); strings.Contains(core.Text, "Create commits only") {
		t.Fatal("rule stayed core after its file left the core tier")
	}
}
