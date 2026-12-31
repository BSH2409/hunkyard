package preferences

import "testing"

func TestClassifyRequest(t *testing.T) {
	for _, tc := range []struct {
		name, prompt, reply string
		wantKind, wantFrom  string
	}{
		{"go-ahead alone", "yes", "", requestSteering, "prompt"},
		{"go-ahead to an offered deletion", "yes", "The branch is merged. Want me to delete the remote branch as well?", requestOperate, "reply"},
		{"go-ahead to an offered question", "sure", "Want me to tell you what changed?", requestSteering, "prompt"},
		{"deletion named in the prompt", "yes delete the branch", "", requestOperate, "prompt"},
		{"remote target", "on 829 we run with -e production", "", requestOperate, "prompt"},
		{"code review", "launch chunk based review of the branch", "", requestReview, "prompt"},
		{"failure", "why is the nightly export failing", "", requestInvestigate, "prompt"},
		{"question", "what does the retry wrapper do?", "", requestQuestion, "prompt"},
		{"change", "please add a retry limit to the importer", "", requestImplement, "prompt"},
		{"plan", "lets plan the migration to the new queue", "", requestPlan, "prompt"},
		{"review of a pull request link, misspelt", "revoew of https://github.com/acme/shop/pull/36873", "", requestReview, "prompt"},
		{"impact check", "i want to check the impact on the staging model after the tunnel move", "", requestInvestigate, "prompt"},
		{"research", "lets research how teams store server credentials", "", requestInvestigate, "prompt"},
		{"slowdown", "the sync monitor slows down every time we deploy now", "", requestInvestigate, "prompt"},
		{"understanding", "i want to understand what exact change you need in the deploy repo", "", requestQuestion, "prompt"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			kind, from := classifyRequest(tc.prompt, tc.reply)
			if kind != tc.wantKind || from != tc.wantFrom {
				t.Fatalf("classifyRequest(%q) = %s from %s, want %s from %s", tc.prompt, kind, from, tc.wantKind, tc.wantFrom)
			}
		})
	}
}

func TestRequestTypeSelectionSkipsCoreAndOutOfScopeRules(t *testing.T) {
	packRule := func(pack, key, status, kind string) rule {
		return rule{"id": "rule_" + key, "origin": "team_pack", "pack": pack, "pack_key": key, "status": status, "scope": map[string]any{"kind": kind, "repo_key": "other"}}
	}
	rules := []rule{
		packRule("shared-conduct", "confirm-active-target", "active", "global"),
		packRule("shared-conduct", "confirm-destructive-action", "core", "global"),
		packRule("shared-conduct", "report-observed-verification", "active", "repository"),
	}
	got := requestTypeSelection(rules, requestOperate, "repo")
	if len(got) != 1 || got[0]["pack_key"] != "confirm-active-target" {
		t.Fatalf("got %v, want only the in-scope non-core rule", got)
	}
}
