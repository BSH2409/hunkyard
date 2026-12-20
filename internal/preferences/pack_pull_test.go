package preferences

import (
	"strings"
	"testing"
)

func TestPulledPackRulesWaitForTheAgent(t *testing.T) {
	t.Setenv("HUNKYARD_PACK_PROMPT_DELIVERY", "")
	s := testStore(t)
	dir := t.TempDir()
	writeHeaderedPack(t, s, dir, "database", map[string]string{
		"queries": "---\nsurface: database\ntier: prompt\n---\n- [bound-values] Pass input-derived SQL values as bound parameters.\n",
		"schema":  "---\nsurface: database\ntier: edit\npaths: db/migrate/**\n---\n- [batch-backfills] Commit a large backfill in bounded batches.\n",
	})
	if _, err := s.importPack(dir, packTarget{scope: "global"}, false); err != nil {
		t.Fatal(err)
	}
	prompt := func() string {
		_, picked, err := s.promptPick("add a database query for invoices", "", "", selectionOptions{})
		if err != nil {
			t.Fatal(err)
		}
		return picked.Text
	}
	if strings.Contains(prompt(), "bound parameters") {
		t.Fatal("by default a prompt-time pack rule was pushed with the prompt")
	}
	index := s.packIndex("", "")
	if !strings.Contains(index, "shared-database") || !strings.Contains(index, "queries") || strings.Contains(index, "schema") || !strings.Contains(index, "pack show") {
		t.Fatalf("index = %q", index)
	}
	shown, err := s.showPack("database", "queries")
	if err != nil || !strings.Contains(shown, "bound parameters") || strings.Contains(shown, "backfill") {
		t.Fatalf("show = %q %v", shown, err)
	}
	if _, err := s.showPack("database", "nothing"); err == nil {
		t.Fatal("unknown topic shown")
	}
	t.Setenv("HUNKYARD_PACK_PROMPT_DELIVERY", "push")
	if !strings.Contains(prompt(), "bound parameters") || s.packIndex("", "") != "" {
		t.Fatal("push delivery did not send the rule with the prompt")
	}
}

func TestPromptSuggestsRelevantPackTopicWithoutSendingRules(t *testing.T) {
	t.Setenv("HUNKYARD_PACK_PROMPT_DELIVERY", "pull")
	s := testStore(t)
	dir := t.TempDir()
	writeHeaderedPack(t, s, dir, "issue-management", map[string]string{
		"triage":  "---\nsurface: communication\ntier: prompt\n---\n- [confirm-report] Record the affected version before confirming the report.\n",
		"backlog": "---\nsurface: communication\ntier: prompt\n---\n- [name-owner] Name the person who can unblock an issue.\n",
	})
	if _, err := s.importPack(dir, packTarget{scope: "global"}, false); err != nil {
		t.Fatal(err)
	}
	cwd := t.TempDir()
	context := func(prompt string) string {
		response := hookResponse(t, s, "UserPromptSubmit", map[string]any{"session_id": "topic-session", "cwd": cwd, "prompt": prompt})
		return textField(record(response["hookSpecificOutput"])["additionalContext"])
	}
	if got := context("triage this issue"); !strings.Contains(got, "shared-issue-management --topic triage") ||
		strings.Contains(got, "affected version") || strings.Contains(got, "--topic backlog") {
		t.Fatalf("triage context = %q", got)
	}
	if got := context("change this button label"); strings.Contains(got, "issue-management") {
		t.Fatalf("unrelated context = %q", got)
	}
	t.Setenv("HUNKYARD_PACK_PROMPT_DELIVERY", "push")
	if got := context("triage this issue"); strings.Contains(got, "--topic triage") {
		t.Fatalf("push context = %q", got)
	}
}
