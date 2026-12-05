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
	index := s.packIndex()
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
	if !strings.Contains(prompt(), "bound parameters") || s.packIndex() != "" {
		t.Fatal("push delivery did not send the rule with the prompt")
	}
}
