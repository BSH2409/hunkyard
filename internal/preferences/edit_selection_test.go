package preferences

import (
	"fmt"
	"strings"
	"testing"
)

func packEditRule(t *testing.T, pack, key string) rule {
	t.Helper()
	r := teamRule(t, "Rule "+pack+" "+key+".", "formatting")
	r["pack"], r["pack_key"], r["id"] = pack, key, packRuleID(pack, key)
	return r
}

func placedFile(placed map[string]packPlacement, file packFile, rules ...rule) {
	for _, r := range rules {
		file.Rules = append(file.Rules, textField(r["id"]))
	}
	for position, r := range rules {
		placed[textField(r["id"])] = packPlacement{file: file, position: position}
	}
}

// authorOrder ranks pack rules with no graded evidence.
func authorOrder(placed map[string]packPlacement) func(rule) float64 {
	return func(r rule) float64 {
		id := textField(r["id"])
		return ruleScores{}.rank(id, "ruby", placed[id], packNow)
	}
}

func keysOf(rules []rule) string {
	keys := make([]string, 0, len(rules))
	for _, r := range rules {
		key := textField(r["pack_key"])
		if key == "" {
			key = "personal"
		}
		keys = append(keys, key)
	}
	return strings.Join(keys, " ")
}

func TestEditCandidateFollowsThePackFileDeclaration(t *testing.T) {
	placed := map[string]packPlacement{}
	rubyRule, promptRule, coreRule, legacy := packEditRule(t, "shared-tidy", "ruby"), packEditRule(t, "shared-tidy", "prompt"), packEditRule(t, "shared-tidy", "core"), packEditRule(t, "shared-tidy", "legacy")
	placedFile(placed, packFile{Name: "reference/ruby.md", Surface: "formatting", Tier: packTierEdit, Languages: []string{"ruby"}}, rubyRule)
	placedFile(placed, packFile{Name: "reference/topics.md", Surface: "formatting", Tier: packTierPrompt}, promptRule)
	placedFile(placed, packFile{Name: "reference/core.md", Surface: "formatting", Tier: packTierCore}, coreRule)
	placedFile(placed, packFile{Name: "reference/formatting.md", Surface: "formatting"}, legacy)
	rubyFile, goFile := []editedFile{editedFileFor("app/models/invoice.rb", "")}, []editedFile{editedFileFor("internal/x/y.go", "")}
	cases := []struct {
		name     string
		r        rule
		files    []editedFile
		surfaces []string
		want     bool
	}{
		{"edit-tier ruby file on a ruby edit", rubyRule, rubyFile, []string{"ruby"}, true},
		{"edit-tier ruby file on a go edit", rubyRule, goFile, nil, false},
		{"prompt-tier file never loads on an edit", promptRule, rubyFile, []string{"formatting"}, false},
		{"core-tier file never loads on an edit", coreRule, rubyFile, []string{"formatting"}, false},
		{"file without a header follows surfaces", legacy, rubyFile, []string{"formatting"}, true},
		{"file without a header needs a matching surface", legacy, goFile, nil, false},
	}
	for _, c := range cases {
		if got := editCandidate(c.r, placed, c.files, c.surfaces); got != c.want {
			t.Errorf("%s: candidate = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestSelectEditRulesKeepsAShareForPacks(t *testing.T) {
	placed := map[string]packPlacement{}
	var candidates, neutral, ruby []rule
	for i := range 12 {
		candidates = append(candidates, personalRule(t, fmt.Sprintf("Personal rule %02d.", i), "ruby"))
	}
	for _, key := range []string{"n1", "n2", "n3"} {
		neutral = append(neutral, packEditRule(t, "shared-tidy", key))
	}
	for _, key := range []string{"r1", "r2", "r3"} {
		ruby = append(ruby, packEditRule(t, "shared-tidy", key))
	}
	placedFile(placed, packFile{Name: "reference/general.md", Tier: packTierEdit}, neutral...)
	placedFile(placed, packFile{Name: "reference/ruby.md", Tier: packTierEdit, Languages: []string{"ruby"}}, ruby...)
	candidates = append(candidates, neutral[2], ruby[1], neutral[0], ruby[2], neutral[1], ruby[0])

	selected := selectEditRules(candidates, placed, []string{"ruby"}, authorOrder(placed))
	if got, want := keysOf(selected), "personal personal personal personal personal r1 n1 r2"; got != want {
		t.Fatalf("selected = %s, want %s", got, want)
	}
	if got, want := keysOf(selectEditRules(candidates[12:], placed, []string{"ruby"}, authorOrder(placed))), "r1 n1 r2 n2 r3 n3"; got != want {
		t.Fatalf("packs alone = %s, want %s", got, want)
	}
	if got := selectEditRules(candidates[:12], placed, []string{"ruby"}, authorOrder(placed)); len(got) != editRuleLimit {
		t.Fatalf("personal alone = %d rules, want %d", len(got), editRuleLimit)
	}
}

func TestEditOutsideTheRepositoryTakesGlobalRulesOnly(t *testing.T) {
	inside := editedFileFor("/work/app/lib/x.rb", "/work/app")
	outside := editedFileFor("/home/dev/notes/x.rb", "/work/app")
	if !inside.inside || inside.name != "lib/x.rb" || outside.inside {
		t.Fatalf("inside = %+v, outside = %+v", inside, outside)
	}
	if !outside.matches("*.rb") || !inside.matches("lib/**") || inside.matches("app/**") {
		t.Fatal("edited files match the wrong globs")
	}
}

func TestEditLoadsLanguagePackRulesForThatLanguageOnly(t *testing.T) {
	s := testStore(t)
	dir := t.TempDir()
	writeHeaderedPack(t, s, dir, "tidy", map[string]string{
		"go":   "---\nsurface: formatting\ntier: edit\nlanguages: go\n---\n- [group-methods] Keep the methods of one Go receiver type together.\n",
		"ruby": "---\nsurface: formatting\ntier: edit\nlanguages: ruby\n---\n- [align-rockets] Align the rockets of a multiline Ruby hash.\n",
	})
	if _, err := s.importPack(dir, packTarget{scope: "global"}, false); err != nil {
		t.Fatal(err)
	}
	goEdit := textField(record(editContext(t, s, "Edit", map[string]any{"file_path": "/repo/internal/server/server.go"})["hookSpecificOutput"])["additionalContext"])
	if !strings.Contains(goEdit, "receiver type") || strings.Contains(goEdit, "rockets") {
		t.Fatalf("go edit context = %q", goEdit)
	}
	rubyEdit := textField(record(editContext(t, s, "Edit", map[string]any{"file_path": "/repo/app/models/user.rb"})["hookSpecificOutput"])["additionalContext"])
	if !strings.Contains(rubyEdit, "rockets") || strings.Contains(rubyEdit, "receiver type") {
		t.Fatalf("ruby edit context = %q", rubyEdit)
	}
}
