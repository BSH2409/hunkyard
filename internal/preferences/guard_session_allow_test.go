package preferences

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestAllowForSessionLastsForThatSession(t *testing.T) {
	s, ruleID := guardedStore(t, "staged_paths", "*-plan.md")
	now := time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC)
	s.config.Clock = func() time.Time { return now }
	repo := guardRepo(t)
	stage(t, repo, "release-plan.md")
	commit := func(session string) (bool, string) {
		return denied(preToolUse(t, s, session, repo, "git commit -m x"))
	}
	if blocked, reason := commit("s1"); !blocked || !strings.Contains(reason, "--once") || !strings.Contains(reason, "--session s1") {
		t.Fatalf("blocked = %v: %q", blocked, reason)
	}
	var out bytes.Buffer
	if code := runGuardCLI([]string{"allow", ruleID, "--session", "s1", "--root", s.config.Root, "--json"}, &out); code != 0 {
		t.Fatalf("allow --session: %s", out.String())
	}
	now = time.Now()
	for range 3 {
		if blocked, reason := commit("s1"); blocked {
			t.Fatalf("blocked in the allowed session: %q", reason)
		}
	}
	if blocked, _ := commit("s2"); !blocked {
		t.Fatal("another session was let through")
	}
	if _, err := s.allowOnce(ruleID); err != nil {
		t.Fatal(err)
	}
	if blocked, _ := commit("s1"); blocked {
		t.Fatal("blocked with both allowances")
	}
	if blocked, _ := commit("s2"); blocked {
		t.Fatal("the allowed session spent the allow-once")
	}
	now = now.Add(sessionOverrideLifetime + time.Hour)
	if blocked, _ := commit("s1"); !blocked {
		t.Fatal("the allowance did not expire")
	}
}

func TestAllowTakesOneDuration(t *testing.T) {
	s, ruleID := guardedStore(t, "staged_paths", "*-plan.md")
	for _, flags := range [][]string{nil, {"--once", "--session", "s1"}, {"--session", ""}} {
		var out bytes.Buffer
		code := runGuardCLI(append([]string{"allow", ruleID, "--root", s.config.Root}, flags...), &out)
		var result map[string]any
		if json.Unmarshal(out.Bytes(), &result) != nil || code != 2 || result["status"] != "usage" {
			t.Errorf("%v: code %d, %s", flags, code, out.String())
		}
	}
	if len(s.loadOverrides()) != 0 {
		t.Fatal("a rejected command granted an override")
	}
}
