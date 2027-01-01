//go:build !windows

package reviewrequests

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/preferences"
	"github.com/BSH2409/hunkyard/internal/tools"
)

func switchedOn(t *testing.T, at time.Time, options map[string]string) string {
	t.Helper()
	home := t.TempDir()
	setNetwork(t, true)
	settings := map[string]string{tools.ReviewAccounts: "octocat, octocat-work", tools.ReviewRepositories: "example/*"}
	for key, value := range options {
		settings[key] = value
	}
	for key, value := range settings {
		if err := tools.SetOption(tools.File(home), key, value); err != nil {
			t.Fatal(err)
		}
	}
	if err := tools.Switch(tools.File(home), tools.Claude, tools.ReviewRequests, true); err != nil {
		t.Fatal(err)
	}
	if err := CountFrom(home, []string{"octocat", "octocat-work"}, at); err != nil {
		t.Fatal(err)
	}
	return home
}

func setNetwork(t *testing.T, isUp bool) {
	previous := preferences.IsNetworkUp
	preferences.IsNetworkUp = func() bool { return isUp }
	t.Cleanup(func() { preferences.IsNetworkUp = previous })
}

func poll(t *testing.T, home string, at time.Time) bool {
	t.Helper()
	hasWork, err := Poll(context.Background(), home, at)
	if err != nil {
		t.Fatal(err)
	}
	return hasWork
}

func recordsIn(t *testing.T, home string) []Record {
	t.Helper()
	records, err := store{home}.all()
	if err != nil {
		t.Fatal(err)
	}
	return records
}

func TestRequestsFromBeforeSwitchingOnAreIgnored(t *testing.T) {
	startGitHub(t, fakeGitHub{Pulls: []*fakePull{requestedPull(101, fakeEvent{"E1", "hubot", "octocat", noon.Add(-time.Minute)})}})
	home := switchedOn(t, noon, nil)
	if poll(t, home, noon.Add(5*time.Minute)) || len(recordsIn(t, home)) != 0 {
		t.Errorf("records %+v", recordsIn(t, home))
	}
}

func TestARequestMadeWhileTheLidWasClosedIsFoundOnce(t *testing.T) {
	startGitHub(t, fakeGitHub{Pulls: []*fakePull{requestedPull(101, fakeEvent{"E1", "hubot", "octocat", noon.Add(time.Hour)})}})
	home := switchedOn(t, noon, nil)
	poll(t, home, noon.Add(time.Minute))
	for _, at := range []time.Time{noon.Add(72 * time.Hour), noon.Add(72*time.Hour + 5*time.Minute)} {
		if !poll(t, home, at) {
			t.Error("no work")
		}
		if records := recordsIn(t, home); len(records) != 1 || len(records[0].Waiting) != 1 {
			t.Errorf("records %+v", records)
		}
	}
}

func TestAFailedPollDoesNotMoveTheStart(t *testing.T) {
	github := startGitHub(t, fakeGitHub{})
	home := switchedOn(t, noon, nil)
	github.change(func(state *fakeGitHub) {
		state.Failure = "error connecting to api.github.com"
		state.Pulls = []*fakePull{requestedPull(101, fakeEvent{"E1", "hubot", "octocat", noon.Add(time.Minute)})}
	})
	if poll(t, home, noon.Add(time.Hour)) {
		t.Error("work without an answer from GitHub")
	}
	github.change(func(state *fakeGitHub) { state.Failure = "" })
	if !poll(t, home, noon.Add(2*time.Hour)) {
		t.Error("the request from before the outage is lost")
	}
}

func TestWithoutANetworkGitHubIsNotAsked(t *testing.T) {
	github := startGitHub(t, fakeGitHub{})
	home := switchedOn(t, noon, nil)
	setNetwork(t, false)
	if poll(t, home, noon.Add(time.Minute)) || len(github.calls()) != 0 {
		t.Errorf("calls %q", github.calls())
	}
}

func TestOneSignedOutAccountDoesNotStopTheOther(t *testing.T) {
	signedIn := map[string]string{"octocat": "token-octocat", "octocat-work": "token-work"}
	onlyWork := map[string]string{"octocat-work": "token-work"}
	github := startGitHub(t, fakeGitHub{Tokens: onlyWork, Pulls: []*fakePull{requestedPull(101, fakeEvent{"E1", "hubot", "octocat-work", noon.Add(time.Minute)})}})
	home := switchedOn(t, noon, nil)
	noticesAfter := func(tokens map[string]string, at time.Time) int {
		github.change(func(state *fakeGitHub) { state.Tokens = tokens })
		poll(t, home, at)
		state, err := readPollState(home)
		if err != nil {
			t.Fatal(err)
		}
		return len(state.SignedOut)
	}
	for i := range 3 {
		if notices := noticesAfter(onlyWork, noon.Add(time.Duration(i+1)*5*time.Minute)); notices != 1 {
			t.Errorf("poll %d: %d notices", i, notices)
		}
	}
	if records := recordsIn(t, home); len(records) != 1 || records[0].Waiting[0].Account != "octocat-work" {
		t.Errorf("records %+v", records)
	}
	if notices := noticesAfter(signedIn, noon.Add(time.Hour)); notices != 0 {
		t.Errorf("%d notices after signing in", notices)
	}
	if notices := noticesAfter(onlyWork, noon.Add(2*time.Hour)); notices != 1 {
		t.Errorf("%d notices after signing out again", notices)
	}
}

func TestBothAccountsAskedGiveOneRun(t *testing.T) {
	startGitHub(t, fakeGitHub{Pulls: []*fakePull{requestedPull(101, fakeEvent{"E1", "hubot", "octocat-work", noon.Add(time.Minute)}, fakeEvent{"E2", "hubot", "octocat", noon.Add(2 * time.Minute)})}})
	home := switchedOn(t, noon, nil)
	poll(t, home, noon.Add(5*time.Minute))
	records := recordsIn(t, home)
	if len(records) != 1 || len(records[0].Waiting) != 2 || records[0].first().Account != "octocat-work" {
		t.Errorf("records %+v", records)
	}
}

func TestASecondPollAtTheSameTimeDoesNothing(t *testing.T) {
	github := startGitHub(t, fakeGitHub{})
	home := switchedOn(t, noon, nil)
	unlock, err := config.TryLockFile(filepath.Join(home, ".hunkyard", "locks", "review-requests-poll.lock"))
	if err != nil || unlock == nil {
		t.Fatal(err)
	}
	defer unlock()
	if poll(t, home, noon.Add(time.Minute)) || len(github.calls()) != 0 {
		t.Errorf("calls %q", github.calls())
	}
}

func TestASwitchedOffToolDoesNotPoll(t *testing.T) {
	github := startGitHub(t, fakeGitHub{})
	home := switchedOn(t, noon, nil)
	if err := tools.Switch(tools.File(home), tools.Claude, tools.ReviewRequests, false); err != nil {
		t.Fatal(err)
	}
	if poll(t, home, noon.Add(time.Minute)) || len(github.calls()) != 0 {
		t.Errorf("calls %q", github.calls())
	}
}
