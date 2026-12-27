package preferences

import (
	"bytes"
	"cmp"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
)

func curationCLIStore(t *testing.T) (*Store, map[string]string) {
	t.Helper()
	s := testStore(t)
	candidate := candidateRule("Prefer early returns.", "global", "", "ruby")
	other := candidateRule("Name tests after behaviour.", "global", "", "testing")
	pinned := candidateRule("Prefer small functions.", "global", "", "ruby")
	pinned["pinned_at"] = "2026-08-19T12:00:00Z"
	retired := candidateRule("Prefer guard clauses.", "global", "", "ruby")
	kept := personalRule(t, "Prefer single exits.", "ruby")
	loser := personalRule(t, "Prefer many exits.", "ruby")
	conflicted(kept, loser)
	seedRules(t, s, candidate, other, pinned, retired, kept, loser)
	if _, err := s.retire(textField(retired["id"])); err != nil {
		t.Fatal(err)
	}
	captured, err := s.Capture(captureInput())
	if err != nil || captured.ID == "" {
		t.Fatalf("capture: %+v %v", captured, err)
	}
	return s, map[string]string{
		"$candidate":      textField(candidate["id"]),
		"$other":          textField(other["id"]),
		"$pinned":         textField(pinned["id"]),
		"$retired":        textField(retired["id"]),
		"$kept":           textField(kept["id"]),
		"$observation":    captured.ID,
		"$created":        ruleID("Use early returns in Ruby.", map[string]any{"kind": "global", "repo_key": nil}, []string{"ruby"}),
		"$createdInOrion": ruleID("Use early returns in Ruby.", map[string]any{"kind": "repository", "repo_key": "orion-a1b2c3d4e5f6"}, []string{"ruby"}),
	}
}

func runCurationCommand(t *testing.T, args ...string) (int, map[string]any) {
	t.Helper()
	var out, errOut bytes.Buffer
	exit := Run(args, strings.NewReader(""), &out, &errOut)
	var payload map[string]any
	if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
		t.Fatalf("output %q is not one JSON object", out.String())
	}
	if errOut.Len() != 0 {
		t.Fatalf("stderr = %q", errOut.String())
	}
	return exit, payload
}

func TestCurationCLI(t *testing.T) {
	usage := map[string]any{"status": "usage", "error_class": "LearnPreferences::CLIUsageError"}
	tests := []struct {
		name      string
		emptyRoot bool
		args      []string
		wantExit  int
		want      map[string]any
		exact     bool
	}{
		{name: "list on an empty root", emptyRoot: true, args: []string{"list", "--json"}, want: map[string]any{"rules": []any{}, "observations": []any{}}},
		{name: "list", args: []string{"list"}, want: map[string]any{"repositories": []any{"acme-a1b2c3d4e5f6"}}},
		{name: "list with an unknown scope", args: []string{"list", "--scope", "team"}, wantExit: 2, want: usage, exact: true},
		{name: "list a key without a scope", args: []string{"list", "--repo-key", "orion-a1b2c3d4e5f6"}, wantExit: 2, want: usage, exact: true},
		{name: "list global rules with a key", args: []string{"list", "--scope", "global", "--repo-key", "orion-a1b2c3d4e5f6"}, wantExit: 2, want: usage, exact: true},
		{name: "list a scope outside a repository", args: []string{"list", "--scope", "repository", "--cwd", "$nonrepo"}, wantExit: 2, want: usage, exact: true},
		{name: "accept", args: []string{"accept", "$candidate", "--json"}, want: map[string]any{"status": "success", "action": "accepted", "rule_id": "$candidate"}},
		{name: "pin", args: []string{"pin", "$candidate"}, want: map[string]any{"status": "success", "action": "pinned", "rule_id": "$candidate"}},
		{name: "unpin", args: []string{"unpin", "$pinned"}, want: map[string]any{"status": "success", "action": "unpinned", "rule_id": "$pinned"}},
		{name: "restore", args: []string{"restore", "$retired"}, want: map[string]any{"status": "success", "action": "restored", "rule_id": "$retired"}},
		{name: "resolve", args: []string{"resolve", "$kept"}, want: map[string]any{"status": "success", "action": "resolved", "rule_id": "$kept"}},
		{name: "rescope with a repository key", args: []string{"rescope", "$candidate", "--scope", "repository", "--repo-key", "orion-a1b2c3d4e5f6"}, want: map[string]any{"status": "success", "action": "rescoped", "rule_id": "$candidate"}},
		{name: "rescope to this repository", args: []string{"rescope", "$candidate", "--scope", "repository"}, want: map[string]any{"status": "success", "action": "rescoped", "rule_id": "$candidate"}},
		{name: "rescope to a directory's repository", args: []string{"rescope", "$candidate", "--scope", "repository", "--cwd", "."}, want: map[string]any{"status": "success", "action": "rescoped", "rule_id": "$candidate"}},
		{name: "rescope to global", args: []string{"rescope", "--scope", "global", "$candidate"}, wantExit: 3, want: map[string]any{"status": "rejected", "error_code": "already_in_scope", "rule_id": "$candidate"}},
		{name: "merge", args: []string{"merge", "--into", "$candidate", "--from", "$other", "--directive", "Prefer early returns in handlers."}, want: map[string]any{"status": "success", "action": "merged", "rule_id": "$candidate"}},
		{name: "merge to a repository", args: []string{"merge", "--into", "$candidate", "--from", "$other", "--scope", "repository", "--repo-key", "orion-a1b2c3d4e5f6", "--surface", "ruby"}, want: map[string]any{"status": "success", "action": "merged", "rule_id": "$candidate"}},
		{name: "edit", args: []string{"edit", "$candidate", "--directive", "Prefer early returns in Ruby."}, want: map[string]any{"status": "success", "action": "edited", "rule_id": "$candidate"}},
		{name: "edit surfaces", args: []string{"edit", "$candidate", "--surface", "ruby", "--surface", "rails"}, want: map[string]any{"status": "success", "action": "edited", "rule_id": "$candidate"}},
		{name: "edit an unknown surface", args: []string{"edit", "$candidate", "--surface", "cobol"}, wantExit: 3, want: map[string]any{"error_code": "invalid_surfaces"}},
		{name: "separate", args: []string{"separate", "$candidate", "$other"}, want: map[string]any{"status": "success", "action": "separated", "rule_id": nil}},
		{name: "ignore", args: []string{"ignore", "$observation"}, want: map[string]any{"status": "success", "action": "ignored", "rule_id": nil}},
		{name: "create", args: []string{"create", "--from", "$observation", "--directive", "Use early returns in Ruby.", "--scope", "global", "--surface", "ruby"}, want: map[string]any{"status": "success", "action": "created", "rule_id": "$created"}},
		{name: "create in the observation's repository", args: []string{"create", "--from", "$observation", "--directive", "Use early returns in Ruby.", "--scope", "repository", "--surface", "ruby"}, want: map[string]any{"status": "success", "action": "created"}},
		{name: "accept an unknown rule", args: []string{"accept", "rule_missing"}, wantExit: 3, want: map[string]any{"status": "rejected", "error_class": "LearnPreferences::ValidationError", "error_code": "unknown_rule", "error": "No rule has the ID rule_missing.", "rule_id": "rule_missing"}, exact: true},
		{name: "pin on an empty root", emptyRoot: true, args: []string{"pin", "rule_missing"}, wantExit: 3, want: map[string]any{"status": "rejected", "error_class": "LearnPreferences::ValidationError", "error_code": "no_rules", "error": "There are no preference rules yet.", "rule_id": nil}, exact: true},
		{name: "ignore an unknown observation", args: []string{"ignore", "obs_missing"}, wantExit: 3, want: map[string]any{"error_code": "unknown_observation"}},
		{name: "merge without --from", args: []string{"merge", "--into", "$candidate"}, wantExit: 2, want: usage, exact: true},
		{name: "merge without --into", args: []string{"merge", "--from", "$other"}, wantExit: 2, want: usage, exact: true},
		{name: "merge with a key but no repository scope", args: []string{"merge", "--into", "$candidate", "--from", "$other", "--repo-key", "orion-a1b2c3d4e5f6"}, wantExit: 2, want: usage, exact: true},
		{name: "rescope without --scope", args: []string{"rescope", "$candidate"}, wantExit: 2, want: usage, exact: true},
		{name: "rescope with a key and a directory", args: []string{"rescope", "$candidate", "--scope", "repository", "--repo-key", "orion-a1b2c3d4e5f6", "--cwd", "."}, wantExit: 2, want: usage, exact: true},
		{name: "rescope to a directory outside a repository", args: []string{"rescope", "$candidate", "--scope", "repository", "--cwd", "$nonrepo"}, wantExit: 2, want: usage, exact: true},
		{name: "accept with two IDs", args: []string{"accept", "$candidate", "$other"}, wantExit: 2, want: usage, exact: true},
		{name: "list with an ID", args: []string{"list", "$candidate"}, wantExit: 2, want: usage, exact: true},
		{name: "separate one rule", args: []string{"separate", "$candidate"}, wantExit: 2, want: usage, exact: true},
		{name: "create without a surface", args: []string{"create", "--from", "$observation", "--directive", "Use early returns in Ruby.", "--scope", "global"}, wantExit: 2, want: usage, exact: true},
		{name: "a flag another command takes", args: []string{"pin", "$candidate", "--directive", "x"}, wantExit: 2, want: usage, exact: true},
		{name: "edit an example", args: []string{"edit", "$candidate", "--prefer", "return unless ok", "--avoid", "if ok ... end"}, want: map[string]any{"status": "success", "action": "edited", "rule_id": "$candidate"}},
		{name: "edit a removal of no example", args: []string{"edit", "$candidate", "--no-example"}, wantExit: 3, want: map[string]any{"error_code": "nothing_to_change"}},
		{name: "edit --prefer without --avoid", args: []string{"edit", "$candidate", "--prefer", "x"}, wantExit: 2, want: usage, exact: true},
		{name: "edit --avoid without --prefer", args: []string{"edit", "$candidate", "--avoid", "x"}, wantExit: 2, want: usage, exact: true},
		{name: "edit an example and --no-example", args: []string{"edit", "$candidate", "--prefer", "x", "--avoid", "y", "--no-example"}, wantExit: 2, want: usage, exact: true},
		{name: "edit an invalid example", args: []string{"edit", "$candidate", "--prefer", "", "--avoid", ""}, wantExit: 3, want: map[string]any{"error_code": "invalid_example", "error": "The prefer side of the example is empty: an example needs both sides."}},
		{name: "merge with an example", args: []string{"merge", "--into", "$candidate", "--from", "$other", "--prefer", "return unless ok", "--avoid", "if ok ... end"}, want: map[string]any{"status": "success", "action": "merged"}},
		{name: "merge with --no-example", args: []string{"merge", "--into", "$candidate", "--from", "$other", "--no-example"}, want: map[string]any{"status": "success", "action": "merged"}},
		{name: "create with an example", args: []string{"create", "--from", "$observation", "--directive", "Use early returns in Ruby.", "--scope", "global", "--surface", "ruby", "--prefer", "return unless ok", "--avoid", "if ok ... end"}, want: map[string]any{"status": "success", "action": "created", "rule_id": "$created"}},
		{name: "create with --no-example", args: []string{"create", "--from", "$observation", "--directive", "Use early returns in Ruby.", "--scope", "global", "--surface", "ruby", "--no-example"}, wantExit: 2, want: usage, exact: true},
		{name: "an example on a command that takes none", args: []string{"pin", "$candidate", "--prefer", "x", "--avoid", "y"}, wantExit: 2, want: usage, exact: true},
		{name: "create by hand", args: []string{"create", "--directive", "Use early returns in Ruby.", "--scope", "global", "--surface", "ruby"}, want: map[string]any{"status": "success", "action": "created", "rule_id": "$created"}, exact: true},
		{name: "create by hand in a repository", args: []string{"create", "--directive", "Use early returns in Ruby.", "--scope", "repository", "--repo-key", "orion-a1b2c3d4e5f6", "--surface", "ruby"}, want: map[string]any{"status": "success", "action": "created", "rule_id": "$createdInOrion"}},
		{name: "create by hand in this repository", args: []string{"create", "--directive", "Use early returns in Ruby.", "--scope", "repository", "--surface", "ruby"}, want: map[string]any{"status": "success", "action": "created"}},
		{name: "create by hand in a directory's repository", args: []string{"create", "--directive", "Use early returns in Ruby.", "--scope", "repository", "--cwd", ".", "--surface", "ruby"}, want: map[string]any{"status": "success", "action": "created"}},
		{name: "create by hand refused for private details", args: []string{"create", "--directive", "Set password = hunter2 in the fixtures.", "--scope", "global", "--surface", "ruby"}, wantExit: 3, want: map[string]any{"status": "rejected", "error_code": "sensitive_content", "error": "The rule was not created: sensitive content.", "rule_id": nil}},
		{name: "create by hand without a surface", args: []string{"create", "--directive", "Use early returns in Ruby.", "--scope", "global"}, wantExit: 2, want: usage, exact: true},
		{name: "create by hand without a directive", args: []string{"create", "--scope", "global", "--surface", "ruby"}, wantExit: 2, want: usage, exact: true},
		{name: "create by hand in an unknown scope", args: []string{"create", "--directive", "Use early returns in Ruby.", "--scope", "team", "--surface", "ruby"}, wantExit: 2, want: usage, exact: true},
		{name: "create by hand with a key and a global scope", args: []string{"create", "--directive", "Use early returns in Ruby.", "--scope", "global", "--repo-key", "orion-a1b2c3d4e5f6", "--surface", "ruby"}, wantExit: 2, want: usage, exact: true},
		{name: "create by hand outside a repository", args: []string{"create", "--directive", "Use early returns in Ruby.", "--scope", "repository", "--cwd", "$nonrepo", "--surface", "ruby"}, wantExit: 2, want: usage, exact: true},
		{name: "create by hand with an example", args: []string{"create", "--directive", "Use early returns in Ruby.", "--scope", "global", "--surface", "ruby", "--prefer", "return unless ok", "--avoid", "if ok ... end"}, wantExit: 2, want: usage, exact: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ids := map[string]string{"$nonrepo": t.TempDir()}
			root := testStore(t).config.Root
			if !tt.emptyRoot {
				var s *Store
				s, ids = curationCLIStore(t)
				ids["$nonrepo"] = t.TempDir()
				root = s.config.Root
			}
			args := []string{}
			for _, arg := range tt.args {
				args = append(args, cmp.Or(ids[arg], arg))
			}
			exit, payload := runCurationCommand(t, append(args, "--root", root)...)
			if exit != tt.wantExit {
				t.Fatalf("exit %d, want %d: %v", exit, tt.wantExit, payload)
			}
			for key, value := range tt.want {
				if text, ok := value.(string); ok {
					value = cmp.Or(ids[text], text)
				}
				if !sameValue(payload[key], value) {
					t.Errorf("%s = %v, want %v", key, payload[key], value)
				}
			}
			if tt.exact && len(payload) != len(tt.want) {
				t.Errorf("output %v has keys beyond %v", payload, tt.want)
			}
		})
	}
}

func TestCurationCLIListsOneScopeToPolish(t *testing.T) {
	s := testStore(t)
	here, err := RepositoryKey(".")
	if err != nil {
		t.Fatal(err)
	}
	global := candidateRule("Prefer early returns.", "global", "", "ruby")
	mergedAway := candidateRule("Return early.", "global", "", "ruby")
	inHere := candidateRule("Prefer early returns here.", "repository", here, "ruby")
	elsewhere := candidateRule("Prefer early returns there.", "repository", "orion-a1b2c3d4e5f6", "ruby")
	seedRules(t, s, global, mergedAway, inHere, elsewhere)
	if _, err := s.MergeRules(RuleMerge{RetainedID: textField(global["id"]), MergedIDs: []string{textField(mergedAway["id"])}}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		args []string
		want []string
	}{
		{name: "global", args: []string{"--scope", "global"}, want: []string{textField(global["id"])}},
		{name: "this repository", args: []string{"--scope", "repository"}, want: []string{textField(inHere["id"])}},
		{name: "a named repository", args: []string{"--scope", "repository", "--repo-key", "orion-a1b2c3d4e5f6"}, want: []string{textField(elsewhere["id"])}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			exit, payload := runCurationCommand(t, append([]string{"list", "--root", s.config.Root}, tc.args...)...)
			if exit != 0 || len(payload) != 2 || len(payload["repositories"].([]any)) == 0 {
				t.Fatalf("exit %d, output %v", exit, payload)
			}
			var got []string
			for _, rule := range payload["rules"].([]any) {
				got = append(got, rule.(map[string]any)["id"].(string))
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("rules = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestCurationCLICreateStoresItsExample(t *testing.T) {
	s, ids := curationCLIStore(t)
	exit, payload := runCurationCommand(t, "create", "--from", ids["$observation"], "--directive", "Use early returns in Ruby.", "--scope", "global", "--surface", "ruby", "--prefer", "return unless ok", "--avoid", "if ok ... end", "--root", s.config.Root)
	if exit != 0 {
		t.Fatalf("exit %d: %v", exit, payload)
	}
	inventory, err := s.Inventory("")
	if err != nil {
		t.Fatal(err)
	}
	want := RuleExample{Prefer: "return unless ok", Avoid: "if ok ... end"}
	for _, rule := range inventory.Rules {
		if rule.ID == ids["$created"] {
			if rule.Example == nil || *rule.Example != want {
				t.Fatalf("example = %v, want %v", rule.Example, want)
			}
			return
		}
	}
	t.Fatalf("rule %s not in the inventory", ids["$created"])
}

func TestCurationCLICreateByHandMatchesTheYard(t *testing.T) {
	s, ids := curationCLIStore(t)
	exit, payload := runCurationCommand(t, "create", "--directive", "Use early returns in Ruby.", "--scope", "global", "--surface", "ruby", "--root", s.config.Root)
	if exit != 0 {
		t.Fatalf("exit %d: %v", exit, payload)
	}
	inventory, err := s.Inventory("")
	if err != nil {
		t.Fatal(err)
	}
	for _, rule := range inventory.Rules {
		if rule.ID == ids["$created"] {
			if rule.Explicit != 1 || rule.ScopeKind != "global" || !slices.Equal(rule.Surfaces, []string{"ruby"}) || rule.Example != nil {
				t.Fatalf("rule = %+v, want an explicit global ruby rule without an example", rule)
			}
			return
		}
	}
	t.Fatalf("rule %s not in the inventory", ids["$created"])
}

func TestCurationCLIReportsALandedMergeWhoseGuardsFailed(t *testing.T) {
	s, ids := curationCLIStore(t)
	if err := s.writeGuards([]guard{{ID: "g_other", Kind: "staged_paths", RuleID: ids["$other"], Patterns: []string{"*-plan.md"}}}); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(s.dataPath("guards.json.lock"), 0700); err != nil {
		t.Fatal(err)
	}
	exit, payload := runCurationCommand(t, "merge", "--into", ids["$candidate"], "--from", ids["$other"], "--root", s.config.Root)
	if exit != 0 || payload["status"] != "success" || payload["action"] != "merged" || !sameValue(payload["orphaned_guards"], []any{"g_other"}) {
		t.Fatalf("exit %d output %v", exit, payload)
	}
	current, err := s.loadCurrent()
	if err != nil {
		t.Fatal(err)
	}
	if payload["generation_id"] != current.ID || payload["rule_id"] != ids["$candidate"] {
		t.Fatalf("generation_id %v rule_id %v, want %s %s", payload["generation_id"], payload["rule_id"], current.ID, ids["$candidate"])
	}
}
