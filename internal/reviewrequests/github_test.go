//go:build !windows

package reviewrequests

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

var (
	noon      = time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	exampleOf = []string{"example/*"}
)

func requestedPull(number int, events ...fakeEvent) *fakePull {
	return &fakePull{Repository: "example/shop", Number: number, Title: "Add delivery transport", Author: "hubot", Head: fmt.Sprintf("head-%d", number), CreatedAt: noon.Add(-48 * time.Hour), Events: events}
}

func requestsOf(t *testing.T, login string, since time.Time) []Request {
	t.Helper()
	signedIn, err := signIn(context.Background(), login)
	if err != nil {
		t.Fatal(err)
	}
	requests, err := signedIn.requests(context.Background(), since, exampleOf, []string{"octocat", "octocat-work"})
	if err != nil {
		t.Fatal(err)
	}
	return requests
}

func TestARequestAndAReRequestAreTwoRequests(t *testing.T) {
	startGitHub(t, fakeGitHub{Pulls: []*fakePull{
		requestedPull(101, fakeEvent{"E1", "hubot", "octocat", noon.Add(time.Minute)}, fakeEvent{"E2", "mona", "someone", noon.Add(time.Minute)}, fakeEvent{"E3", "mona", "octocat", noon.Add(time.Hour)}),
		requestedPull(102, fakeEvent{"E4", "hubot", "octocat", noon.Add(time.Minute)}),
	}})
	requests := requestsOf(t, "octocat", noon)
	var found []string
	for _, request := range requests {
		found = append(found, fmt.Sprintf("%s %s#%d by %s for %s at %s", request.ID, request.Repository, request.Number, request.By, request.Account, request.Head))
	}
	want := []string{"E1 example/shop#101 by hubot for octocat at head-101", "E3 example/shop#101 by mona for octocat at head-101", "E4 example/shop#102 by hubot for octocat at head-102"}
	if !slices.Equal(found, want) {
		t.Errorf("found %q", found)
	}
	if first := requests[0]; first.Kind != Requested || first.Title != "Add delivery transport" || first.URL != "https://github.com/example/shop/pull/101" || first.Author != "hubot" {
		t.Errorf("request = %+v", first)
	}
}

func TestOnlyRequestsAfterSinceCount(t *testing.T) {
	startGitHub(t, fakeGitHub{Pulls: []*fakePull{requestedPull(101, fakeEvent{"E1", "hubot", "octocat", noon.Add(-time.Second)})}})
	if requests := requestsOf(t, "octocat", noon); len(requests) != 0 {
		t.Errorf("found %+v", requests)
	}
}

func TestWhatCountsAsAMention(t *testing.T) {
	for text, want := range map[string]bool{
		"@octocat review please":             true,
		"Done (@Octocat).":                   true,
		"line\n@octocat":                     true,
		"@octocat-work look":                 false,
		"me@octocat.com":                     false,
		"example/@octocat/x":                 false,
		"> @octocat review please\n\nAgreed": false,
		"> Fixed.\n\n@octocat review please": true,
		"run `ping @octocat` first":          false,
		"```\n@octocat\n```\nabove":          false,
	} {
		if got := mentions(text, "octocat"); got != want {
			t.Errorf("%q: %v", text, got)
		}
	}
}

func TestAMentionAmongManyCommentsIsFound(t *testing.T) {
	pull := requestedPull(101)
	for i := range 130 {
		pull.Comments = append(pull.Comments, fakeComment{fmt.Sprintf("C%d", i), "hubot", "still working", noon.Add(time.Duration(i) * time.Minute)})
	}
	pull.Comments[120].Text = "@octocat this is ready. " + strings.Repeat("é", 600)
	pull.Comments[3].Text, pull.Comments[3].At = "@octocat too early", noon.Add(-time.Hour)
	startGitHub(t, fakeGitHub{Pulls: []*fakePull{pull}})
	requests := requestsOf(t, "octocat", noon)
	if len(requests) != 1 || requests[0].ID != "C120" || requests[0].Kind != Mentioned || requests[0].By != "hubot" {
		t.Fatalf("found %+v", requests)
	}
	if length := len([]rune(requests[0].Text)); length != 500 {
		t.Errorf("%d characters", length)
	}
}

func TestAMentionInTheDescriptionIsFound(t *testing.T) {
	pull := requestedPull(101)
	pull.Description, pull.CreatedAt = "Ready.\n\n@octocat please review", noon.Add(time.Minute)
	startGitHub(t, fakeGitHub{Pulls: []*fakePull{pull}})
	if requests := requestsOf(t, "octocat", noon); len(requests) != 1 || requests[0].Kind != Mentioned || requests[0].By != "hubot" {
		t.Errorf("found %+v", requests)
	}
}

func TestWhoMayAsk(t *testing.T) {
	pull := requestedPull(101, fakeEvent{"E1", "reader", "octocat", noon.Add(time.Minute)}, fakeEvent{"E2", "stranger", "octocat", noon.Add(time.Minute)})
	for i := range 5 {
		pull.Comments = append(pull.Comments, fakeComment{fmt.Sprintf("C%d", i), "mona", "@octocat review", noon.Add(time.Minute)})
	}
	github := startGitHub(t, fakeGitHub{Pulls: []*fakePull{pull}, Permissions: map[string]string{"reader": "read", "stranger": "none"}})
	if requests := requestsOf(t, "octocat", noon); len(requests) != 5 || requests[0].By != "mona" {
		t.Errorf("found %+v", requests)
	}
	asked := 0
	for _, call := range github.calls() {
		if strings.Contains(call, "collaborators/mona/permission") {
			asked++
		}
	}
	if asked != 1 {
		t.Errorf("asked %d times about mona", asked)
	}
}

func TestOwnPullRequestsAndOtherRepositoriesAreIgnored(t *testing.T) {
	own, other := requestedPull(101), requestedPull(102, fakeEvent{"E2", "hubot", "octocat", noon.Add(time.Minute)})
	own.Author, own.Comments = "Octocat", []fakeComment{{"C1", "hubot", "@octocat done", noon.Add(time.Minute)}}
	other.Repository = "elsewhere/shop"
	// Asking the other account of the same person is still their own pull request.
	ofOtherAccount := requestedPull(103, fakeEvent{"E3", "hubot", "octocat", noon.Add(time.Minute)})
	ofOtherAccount.Author = "octocat-work"
	startGitHub(t, fakeGitHub{Pulls: []*fakePull{own, other, ofOtherAccount}})
	if requests := requestsOf(t, "octocat", noon); len(requests) != 0 {
		t.Errorf("found %+v", requests)
	}
}

func TestTheTokenStaysWithItsAccount(t *testing.T) {
	t.Setenv("GH_TOKEN", "someone-elses")
	t.Setenv("GITHUB_TOKEN", "someone-elses")
	github := startGitHub(t, fakeGitHub{Pulls: []*fakePull{requestedPull(101, fakeEvent{"E1", "hubot", "octocat", noon.Add(time.Minute)}, fakeEvent{"E2", "hubot", "octocat-work", noon.Add(time.Minute)})}})
	for _, login := range []string{"octocat", "octocat-work"} {
		if requests := requestsOf(t, login, noon); len(requests) != 1 || requests[0].Account != login {
			t.Errorf("%s found %+v", login, requests)
		}
	}
	token := ""
	for _, call := range github.calls() {
		used, command, _ := strings.Cut(call, " ")
		switch {
		case strings.HasPrefix(command, "auth token"):
			token = map[bool]string{true: "token-work", false: "token-octocat"}[strings.HasSuffix(command, "octocat-work")]
		case !strings.HasPrefix(command, "api ") || used != token:
			t.Errorf("unexpected call %q", call)
		}
	}
}

func TestFailuresAreTold(t *testing.T) {
	github := startGitHub(t, fakeGitHub{Tokens: map[string]string{"octocat": "token-octocat"}})
	if _, err := signIn(context.Background(), "octocat-work"); !errors.Is(err, errSignedOut) {
		t.Errorf("without a login: %v", err)
	}
	signedIn, err := signIn(context.Background(), "octocat")
	if err != nil {
		t.Fatal(err)
	}
	for failure, want := range map[string]error{
		"gh: Bad credentials (HTTP 401)":                                                         errSignedOut,
		"error connecting to api.github.com\ncheck your internet connection":                     errOffline,
		"Post \"https://api.github.com/graphql\": dial tcp: lookup api.github.com: no such host": errOffline,
	} {
		github.change(func(state *fakeGitHub) { state.Failure = failure })
		if _, err := signedIn.requests(context.Background(), noon, exampleOf, nil); !errors.Is(err, want) {
			t.Errorf("%q: %v", failure, err)
		}
	}
}

func TestAPullRequestIsReadWithItsChecks(t *testing.T) {
	pull := requestedPull(101)
	pull.Base, pull.MergeBase, pull.Additions, pull.Description, pull.FailingChecks = "base-1", "merge-1", 12, "Adds it.", []string{"test (linux)"}
	github := startGitHub(t, fakeGitHub{Pulls: []*fakePull{pull}})
	signedIn, err := signIn(context.Background(), "octocat")
	if err != nil {
		t.Fatal(err)
	}
	read, err := signedIn.pull(context.Background(), "example/shop", 101)
	if err != nil || !read.IsOpen || read.Head != "head-101" || read.MergeBase != "merge-1" || read.ChangedLines != 12 || read.Description != "Adds it." || !slices.Equal(read.FailingChecks, []string{"test (linux)"}) {
		t.Errorf("read %+v, %v", read, err)
	}
	github.change(func(state *fakeGitHub) { state.Pulls[0].ClosedAt = noon })
	if read, err := signedIn.pull(context.Background(), "example/shop", 101); err != nil || read.IsOpen || !read.ClosedAt.Equal(noon) {
		t.Errorf("read %+v, %v", read, err)
	}
	if _, err := signedIn.pull(context.Background(), "example/../shop", 101); err == nil {
		t.Error("read a repository that cannot exist")
	}
}

func TestAskingYourselfCountsOnlyAsAReviewer(t *testing.T) {
	of := func(number int, author string) *fakePull {
		pull := requestedPull(number, fakeEvent{fmt.Sprintf("E%d", number), "octocat", "octocat", noon.Add(time.Minute)})
		pull.Author = author
		pull.Comments = []fakeComment{{fmt.Sprintf("C%d", number), "octocat", "@octocat please review", noon.Add(time.Minute)}}
		return pull
	}
	startGitHub(t, fakeGitHub{Pulls: []*fakePull{of(101, "hubot"), of(102, "octocat"), of(103, "octocat-work")}})
	requests := requestsOf(t, "octocat", noon)
	if len(requests) != 1 || requests[0].ID != "E101" || requests[0].Kind != Requested || requests[0].By != "octocat" {
		t.Errorf("found %+v", requests)
	}
}
