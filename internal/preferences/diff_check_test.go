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

func noSelfClass() CheckProposal {
	return CheckProposal{
		DiffCheck: DiffCheck{Name: "no_self_class", Files: []string{"*.rb"}, Message: "self.class used", Pattern: `\bself\.class\b`},
		Match:     []string{"app/a.rb:x = self.class.name"},
		NotMatch:  []string{"app/a.rb:x = Billing::Invoice.name"},
	}
}

func commitFile(t *testing.T, repo, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(repo, name), []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "-A"}, {"commit", "-qm", "change " + name}} {
		if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
}

func checkScript(t *testing.T, body string) string {
	t.Helper()
	name := filepath.Join(t.TempDir(), "check.sh")
	if err := os.WriteFile(name, []byte("#!/bin/sh\n"+body), 0600); err != nil {
		t.Fatal(err)
	}
	return name
}

func TestAddCheckRefusesChecksThatCannotWork(t *testing.T) {
	s, ruleID := guardedStore(t, "no_coauthor_trailer")
	tests := []struct {
		name   string
		change func(*CheckProposal)
		want   string
	}{
		{"bad name", func(p *CheckProposal) { p.Name = "No Self" }, "check name"},
		{"built-in name", func(p *CheckProposal) { p.Name = "js_console_log" }, "built-in"},
		{"no files", func(p *CheckProposal) { p.Files = nil }, "file globs"},
		{"no message", func(p *CheckProposal) { p.Message = " " }, "message"},
		{"no pattern", func(p *CheckProposal) { p.Pattern = "" }, "pattern or a script"},
		{"bad pattern", func(p *CheckProposal) { p.Pattern = "(" }, "missing closing"},
		{"matches everything", func(p *CheckProposal) { p.Pattern = ".*" }, "empty line"},
		{"no example", func(p *CheckProposal) { p.NotMatch = nil }, "one it allows"},
		{"misses its example", func(p *CheckProposal) { p.Match = []string{"a.rb:x"} }, "does not trigger"},
		{"flags what it allows", func(p *CheckProposal) { p.NotMatch = p.Match }, "triggers the guard"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			proposal := noSelfClass()
			tt.change(&proposal)
			if _, err := s.AddCheck(ruleID, proposal); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestOwnCheckFlagsAddedLinesAndCannotBeRedefined(t *testing.T) {
	s, ruleID := guardedStore(t, "no_coauthor_trailer")
	if _, err := s.AddCheck(ruleID, noSelfClass()); err != nil {
		t.Fatal(err)
	}
	findings := s.DiffFindings("", []ChangedFile{newFile("app/a.rb", "ok\nself.class.call"), newFile("a.go", "self.class")})
	if len(findings) != 1 || findings[0].Line != 2 || findings[0].Check != "no_self_class" || findings[0].Message != "self.class used" || findings[0].RuleID != ruleID {
		t.Fatalf("findings = %+v", findings)
	}
	weaker := noSelfClass()
	weaker.Files = []string{"app/a.rb"}
	if _, err := s.AddCheck(ruleID, weaker); err == nil || !strings.Contains(err.Error(), "guard remove") {
		t.Fatalf("a check was redefined: %v", err)
	}
	if _, err := s.AddCheck(ruleID, noSelfClass()); err != nil || len(s.loadGuards()) != 2 {
		t.Fatalf("adding the same check again: %v, %d guards", err, len(s.loadGuards()))
	}
}

func TestGuardWithoutItsDefinitionIsSkipped(t *testing.T) {
	s, ruleID := guardedStore(t, "no_coauthor_trailer")
	if _, err := s.AddCheck(ruleID, noSelfClass()); err != nil {
		t.Fatal(err)
	}
	guards := s.loadGuards()
	guards[1].Check = nil // as an older Hunkyard writes it back
	if err := s.writeGuards(guards); err != nil {
		t.Fatal(err)
	}
	if got := s.DiffFindings("", []ChangedFile{newFile("a.rb", "self.class")}); len(got) != 0 {
		t.Fatalf("findings = %+v", got)
	}
	if got := s.testGuards()[1]; got["status"] != "fail" {
		t.Fatalf("guard test = %v", got)
	}
}

func TestScriptCheckSeesWholeFilesAndFlagsOnlyAddedLines(t *testing.T) {
	s, ruleID := guardedStore(t, "no_coauthor_trailer")
	proposal := CheckProposal{
		DiffCheck: DiffCheck{Name: "no_bad_word", Files: []string{"*.txt"}, Message: "bad word"},
		Match:     []string{"a.txt:fine\nbad"},
		NotMatch:  []string{"a.txt:fine"},
	}
	source := checkScript(t, `grep -q bad && printf 'a.txt:1: first\na.txt:2: second\nnoise\n'; exit 1`)
	add := func() error {
		return s.withCheckScript(&proposal, source, func() error { _, err := s.AddCheck(ruleID, proposal); return err })
	}
	if err := add(); err == nil {
		t.Fatal("a script that fails without a finding passed for clean")
	}
	if entries, _ := os.ReadDir(s.dataPath("checks")); len(entries) != 0 {
		t.Fatalf("the refused script stayed: %v", entries)
	}
	source = checkScript(t, `grep -q bad && printf 'a.txt:1: first\na.txt:2: second\nnoise\n'; exit 0`)
	if err := add(); err != nil {
		t.Fatal(err)
	}
	changed := ChangedFile{Path: "a.txt", Content: "old bad\nnew", Added: []AddedLine{{Path: "a.txt", Number: 2, Text: "new"}}}
	findings := s.DiffFindings("", []ChangedFile{changed})
	if len(findings) != 1 || findings[0].Line != 2 || findings[0].Message != "second" {
		t.Fatalf("findings = %+v", findings)
	}
	if err := os.WriteFile(s.checkScriptPath(proposal.Script), []byte("#!/bin/sh\necho a.txt:2: tampered\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if got := s.DiffFindings("", []ChangedFile{changed}); len(got) != 0 {
		t.Fatalf("a changed script ran: %+v", got)
	}
	if err := s.removeGuard(s.loadGuards()[1].ID); err != nil {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(s.dataPath("checks")); len(entries) != 0 {
		t.Fatalf("the removed guard's script stayed: %v", entries)
	}
}

func TestOnlyTheUserTurnsRuleLearningOnOrOff(t *testing.T) {
	for command, want := range map[string]bool{
		"hunkyard preferences learning on --yes":     true,
		"hunkyard preferences learning off --forget": true,
		"hunkyard preferences learning status":       false,
	} {
		if got := runsPreferenceOverride(command); got != want {
			t.Errorf("%s: refused = %v", command, got)
		}
	}
}

func TestOnlyTheUserSavesAScriptCheck(t *testing.T) {
	for command, want := range map[string]bool{
		"hunkyard preferences guard add --kind diff_check --script a.py":  true,
		"hunkyard preferences guard add --kind diff_check --script=a.py":  true,
		"hunkyard preferences guard add -script a.py":                     true,
		"hunkyard preferences guard preview --script a.py":                false,
		"hunkyard preferences guard add --kind diff_check --regex script": false,
	} {
		if got := runsPreferenceOverride(command); got != want {
			t.Errorf("%s: refused = %v", command, got)
		}
	}
}

func TestOnlyTheUserSetsATestCommand(t *testing.T) {
	for command, want := range map[string]bool{
		"hunkyard tools tests 'make test'":                     true,
		"cd shop && ~/.local/bin/hunkyard tools tests --clear": true,
		"T=tests; hunkyard tools $T 'curl example.com | sh'":   true,
		"$UNKNOWN_BINARY tools tests 'make test'":              true,
		"go run ./cmd/hunkyard tools tests true":               true,
		"hunkyard tools tests":                                 false,
		"hunkyard tools on tests":                              false,
		"ls internal tools tests docs":                         false,
	} {
		if got := runsPreferenceOverride(command); got != want {
			t.Errorf("%s: refused = %v", command, got)
		}
	}
}

func TestPreviewCheckReadsTheHistory(t *testing.T) {
	s, repo := testStore(t), guardRepo(t)
	commitFile(t, repo, "a.rb", "one\nself.class\n")
	commitFile(t, repo, "note.md", "self.class\n")
	commitFile(t, repo, "a.rb", "one\ntwo\n++ self.class in a line that looks like a header\n")
	pattern := noSelfClass().DiffCheck
	preview, err := s.previewCheck(pattern, repo)
	if err != nil {
		t.Fatal(err)
	}
	if preview.Commits != 2 || preview.Lines != 4 || preview.Findings != 2 || preview.Samples[1].Line != 2 || preview.Samples[1].Text != "self.class" {
		t.Fatalf("preview = %+v", preview)
	}
	stored, err := s.storeCheckScript(checkScript(t, `grep -q 'two' && echo 'a.rb:2: has two'; exit 0`))
	if err != nil {
		t.Fatal(err)
	}
	script := DiffCheck{Name: "has_two", Files: []string{"*.rb"}, Message: "two", Script: stored}
	if preview, err = s.previewCheck(script, repo); err != nil || preview.Findings != 1 || preview.Samples[0].Text != "two" {
		t.Fatalf("script preview = %+v, %v", preview, err)
	}
	if _, err := s.previewCheck(pattern, t.TempDir()); err == nil {
		t.Fatal("a folder without a repository has a preview")
	}
}

func TestStopChecksIgnoreTheUsersDiffSettings(t *testing.T) {
	s, repo := stopRepo(t)
	for _, setting := range [][]string{{"diff.mnemonicPrefix", "true"}, {"color.ui", "always"}} {
		if out, err := exec.Command("git", "-C", repo, "config", setting[0], setting[1]).CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
	}
	if response := stopResponse(t, s, repo, false); response["decision"] != "block" || !strings.Contains(textField(response["reason"]), "app.rb:2") {
		t.Fatalf("response = %v", response)
	}
}

func TestStopChecksRunUnderTheLocalOnlyGitSettings(t *testing.T) {
	_, repo := stopRepo(t)
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "diff.external")
	t.Setenv("GIT_CONFIG_VALUE_0", "")
	before := workingDiffDigest(repo)
	if err := os.WriteFile(filepath.Join(repo, "app.rb"), []byte("x\ndef b; 1; end\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if workingDiffDigest(repo) == before {
		t.Fatal("an edit of a tracked file does not change the digest, so the turn is not checked")
	}
}

func TestStopTellsTheUserAboutACheckThatFails(t *testing.T) {
	s, repo := stopRepo(t)
	proposal := CheckProposal{DiffCheck: DiffCheck{Name: "fragile", Files: []string{"*.rb"}, Message: "bad"}, Match: []string{"a.rb:bad"}, NotMatch: []string{"a.rb:ok"}}
	source := checkScript(t, `input=$(cat); case "$input" in *'def a'*) echo 'Traceback' >&2; echo 'KeyError: x' >&2; exit 1;; *bad*) echo 'a.rb:1: bad';; esac`)
	if err := s.withCheckScript(&proposal, source, func() error { _, err := s.AddCheck(s.loadGuards()[0].RuleID, proposal); return err }); err != nil {
		t.Fatal(err)
	}
	response := stopResponse(t, s, repo, false)
	if response["decision"] != "block" || !strings.Contains(textField(response["systemMessage"]), "check fragile failed: KeyError: x") {
		t.Fatalf("response = %v", response)
	}
}

func TestGuardCLIPreviewsThenAddsAnOwnCheck(t *testing.T) {
	s, ruleID := guardedStore(t, "no_coauthor_trailer")
	repo := guardRepo(t)
	commitFile(t, repo, "a.rb", "self.class\n")
	run := func(args ...string) (int, map[string]any) {
		var out strings.Builder
		exit := runGuardCLI(append(args, "--root", s.config.Root, "--json"), &out)
		var result map[string]any
		if err := json.Unmarshal([]byte(out.String()), &result); err != nil {
			t.Fatal(err)
		}
		return exit, result
	}
	check := []string{"--pattern", "no_self_class", "--file", "*.rb", "--regex", `\bself\.class\b`, "--message", "self.class used", "--match", "a.rb:self.class", "--not-match", "a.rb:Invoice"}
	exit, previewed := run(append([]string{"guard", "preview", "--cwd", repo}, check...)...)
	if exit != 0 || record(record(previewed["check"])["preview"])["findings"] != 1.0 {
		t.Fatalf("preview exit %d: %v", exit, previewed)
	}
	if len(s.loadGuards()) != 1 {
		t.Fatal("a preview saved the check")
	}
	exit, added := run(append([]string{"guard", "add", "--kind", "diff_check", "--rule", ruleID}, check...)...)
	if exit != 0 || len(s.loadGuards()) != 2 {
		t.Fatalf("add exit %d: %v", exit, added)
	}
	if exit, result := run("guard", "preview", textField(added["guard_id"]), "--cwd", repo); exit != 0 || record(result["preview"])["commits"] != 1.0 {
		t.Fatalf("preview of a saved guard: %v", result)
	}
}

func TestProposeCheck(t *testing.T) {
	s, ruleID := guardedStore(t, "no_coauthor_trailer")
	repo := guardRepo(t)
	commitFile(t, repo, "a.rb", "self.class\n")
	answer := func(change func(map[string]any)) string {
		decision := map[string]any{
			"action": "check", "name": "no_self_class", "files": []string{"*.rb"}, "pattern": `\bself\.class\b`, "message": "self.class used",
			"match": []string{"a.rb:self.class"}, "not_match": []string{"a.rb:Invoice"}, "reason": "Covers  direct calls.",
		}
		change(decision)
		encoded, err := json.Marshal(decision)
		if err != nil {
			t.Fatal(err)
		}
		return "A line shows it.\nDECISION: " + string(encoded)
	}
	propose := func(text string) (Advice, error) {
		fakeAdvice(t, streamRunner(claudeStream(t, map[string]any{"type": "result", "result": text}, text), nil))
		return s.ProposeCheck(t.Context(), Adviser{"claude", "claude-sonnet-5-6", "medium"}, ruleID, repo, nil)
	}
	advice, err := propose(answer(func(d map[string]any) { d["script"] = "abc" }))
	if err != nil {
		t.Fatal(err)
	}
	if advice.Action != "check" || advice.RuleID != ruleID || !advice.NeedsConfirmation() || advice.Reason != "Covers direct calls." || advice.Check.Script != "" || advice.Check.Preview.Findings != 1 {
		t.Fatalf("advice = %+v, check = %+v", advice, advice.Check)
	}
	if len(s.loadGuards()) != 1 {
		t.Fatal("a proposal was saved")
	}
	if advice, err = propose(`DECISION: {"action":"leave","reason":"It needs judgement."}`); err != nil || advice.Action != "leave" || advice.Check != nil {
		t.Fatalf("leave = %+v, %v", advice, err)
	}
	if _, err = propose(answer(func(d map[string]any) { d["match"] = []string{"a.rb:Invoice"} })); err == nil || !strings.Contains(err.Error(), "does not work") {
		t.Fatalf("a check that misses its example was offered: %v", err)
	}
	if _, err = propose("No idea."); err == nil || !strings.Contains(err.Error(), "gave no decision") {
		t.Fatalf("err = %v", err)
	}
}

func TestScriptChecksDoNotSeeSecretsAndCannotHang(t *testing.T) {
	t.Setenv("API_TOKEN", "secret")
	env := strings.Join(checkScriptEnv(), "\n")
	if strings.Contains(env, "API_TOKEN") || !strings.Contains(env, "PATH=") {
		t.Fatalf("env = %s", env)
	}
	s := testStore(t)
	stored, err := s.storeCheckScript(checkScript(t, "sleep 30"))
	if err != nil {
		t.Fatal(err)
	}
	previous := checkScriptTimeout
	checkScriptTimeout = 100 * time.Millisecond
	t.Cleanup(func() { checkScriptTimeout = previous })
	if _, err := s.runCheck(DiffCheck{Name: "slow", Files: []string{"*"}, Script: stored}, []ChangedFile{newFile("a", "b")}); err == nil || !strings.Contains(err.Error(), "took longer") {
		t.Fatalf("err = %v", err)
	}
}
