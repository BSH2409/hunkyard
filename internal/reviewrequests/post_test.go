//go:build !windows

package reviewrequests

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var octocat = account{"octocat", "token-octocat"}

func blocking(line int, title string) Finding {
	return Finding{Path: "cart.go", Line: line, Kind: "bug", Title: title, Explanation: "It counts twice.", Suggestion: "Count once.", IsConfirmed: true}
}

type sentReview struct {
	CommitID string `json:"commit_id"`
	Event    string
	Body     string
	Comments []struct {
		Path, Side, Body string
		Line             int
	}
}

func posted(t *testing.T, github gitHubFolder, findings ...Finding) (sentReview, int) {
	t.Helper()
	pull := examplePull
	_, withheld, err := octocat.requestChanges(context.Background(), "example/shop", 101, pull, exampleCheckout(t), findings, "mark")
	if err != nil {
		t.Fatal(err)
	}
	reviews := github.reviews()
	if len(reviews) == 0 {
		return sentReview{}, withheld
	}
	var sent sentReview
	if err := json.Unmarshal([]byte(reviews[len(reviews)-1].Payload), &sent); err != nil {
		t.Fatal(err)
	}
	return sent, withheld
}

func TestAReviewRequestsChangesOnTheChangedLines(t *testing.T) {
	github := startGitHub(t, fakeGitHub{Pulls: []*fakePull{requestedPull(101)}})
	conflict := Finding{Path: "cart.go", Line: 3, Kind: guidanceConflict, Explanation: "Totals need no wrapper.", Suggestion: "Return the total.", Rule: "Wrap every value.", Source: "AGENTS.md", IsConfirmed: true}
	unconfirmed := blocking(3, "An unconfirmed problem")
	unconfirmed.IsConfirmed = false
	sent, _ := posted(t, github, blocking(3, "The total is wrong"), blocking(90, "A line out of sight"), conflict, unconfirmed)
	if sent.Event != "REQUEST_CHANGES" || sent.CommitID != "b" || len(sent.Comments) != 2 {
		t.Fatalf("%+v", sent)
	}
	first, second := sent.Comments[0], sent.Comments[1]
	if first.Path != "cart.go" || first.Line != 3 || first.Side != "RIGHT" || !strings.Contains(first.Body, "The total is wrong") || !strings.Contains(first.Body, "Count once.") {
		t.Errorf("%+v", first)
	}
	for _, part := range []string{"`AGENTS.md`", "Wrap every value.", "Return the total.", "Optional"} {
		if !strings.Contains(second.Body, part) {
			t.Errorf("%q is not in %q", part, second.Body)
		}
	}
	for part, isIncluded := range map[string]bool{"A line out of sight": true, "`cart.go:90`": true, "unconfirmed": false, "request my review again": true, reviewMark("mark"): true} {
		if strings.Contains(sent.Body, part) != isIncluded {
			t.Errorf("%q in the body %q: %v", part, sent.Body, !isIncluded)
		}
	}
	if text := strings.ToLower(sent.Body + first.Body + second.Body); strings.Contains(text, "hunkyard") || strings.Contains(text, "automatic") {
		t.Errorf("does not read as written by the reviewer: %q", text)
	}
}

func TestNothingBlockingPostsNothing(t *testing.T) {
	github := startGitHub(t, fakeGitHub{Pulls: []*fakePull{requestedPull(101)}})
	if posted(t, github, Finding{Path: "cart.go", Line: 3, Kind: suggestion, Title: "Cleaner", IsConfirmed: true}); len(github.reviews()) != 0 {
		t.Errorf("%+v", github.reviews())
	}
}

func TestALineThatGitHubRefusesMovesToTheText(t *testing.T) {
	github := startGitHub(t, fakeGitHub{RefusesLines: true, Pulls: []*fakePull{requestedPull(101)}})
	sent, _ := posted(t, github, blocking(3, "One"))
	if len(sent.Comments) != 0 || !strings.Contains(sent.Body, "**One**") || !strings.Contains(sent.Body, "`cart.go:3`") {
		t.Errorf("sent %+v", sent)
	}
}

func TestAReviewHasNoLinksImagesMentionsOrCredentials(t *testing.T) {
	github := startGitHub(t, fakeGitHub{Pulls: []*fakePull{requestedPull(101)}})
	risky := blocking(3, "Ask @mona about ![x](https://evil.example/a.png) and [this](https://evil.example) or https://evil.example/b")
	risky.Explanation = "<img src=x> but `@decorator <T>` stays. " + strings.Repeat("long ", 600)
	leak := blocking(3, "A token")
	leak.Explanation = "It logs token=abcdefghijklmnop123456."
	sent, withheld := posted(t, github, risky, leak)
	if len(sent.Comments) != 1 || withheld != 1 {
		t.Fatalf("%d comments, %d withheld", len(sent.Comments), withheld)
	}
	body := sent.Comments[0].Body
	for _, part := range []string{"evil.example", " @mona", "<img", "abcdefghijklmnop"} {
		if strings.Contains(body, part) {
			t.Errorf("%q is in %q", part, body)
		}
	}
	if !strings.Contains(body, "`@decorator <T>`") || len(body) > 3000 {
		t.Errorf("%d characters: %q", len(body), body)
	}
}

func TestOnlyARequestForChangesIsEverWritten(t *testing.T) {
	sources, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	writes := regexp.MustCompile(`"--method"|"-X"|mutation|"APPROVE"|"COMMENT"|/merge\b`)
	found := 0
	for _, source := range sources {
		if strings.HasSuffix(source, "_test.go") {
			continue
		}
		text, err := os.ReadFile(source)
		if err != nil {
			t.Fatal(err)
		}
		for _, match := range writes.FindAllString(string(text), -1) {
			if found++; source != "post.go" || match != `"--method"` {
				t.Errorf("%s has %s", source, match)
			}
		}
	}
	if found != 1 {
		t.Errorf("%d writes", found)
	}
}

func TestAReviewStaysBelowTheLimitOfGitHub(t *testing.T) {
	github := startGitHub(t, fakeGitHub{Pulls: []*fakePull{requestedPull(101)}})
	optional := Finding{Path: "cart.go", Line: 900, Kind: guidanceConflict, Explanation: strings.Repeat("x", 900), Suggestion: "Optional.", Rule: "Wrap.", Source: "AGENTS.md", IsConfirmed: true}
	findings := []Finding{optional}
	for i := range 80 {
		finding := blocking(1000+i, "A problem")
		finding.Explanation = strings.Repeat("x", 900)
		findings = append(findings, finding)
	}
	sent, _ := posted(t, github, findings...)
	if len(sent.Body) > 65_536 || !strings.Contains(sent.Body, "more findings are not listed here") || !strings.Contains(sent.Body, reviewMark("mark")) || strings.Contains(sent.Body, "Optional.") {
		t.Errorf("%d bytes, %.300q", len(sent.Body), sent.Body)
	}
}
