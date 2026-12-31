//go:build !windows

package reviewrequests

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/tools"
)

// desk is one laptop with the tool switched on, a pull request that waits for a
// review, and a chat.
type desk struct {
	t          *testing.T
	home       string
	github     gitHubFolder
	agent      fakeAgent
	repository repositoryOn
	mutex      sync.Mutex
	messages   []string
	arrivedAt  []time.Time
	isChatDown bool
}

func startDesk(t *testing.T, options map[string]string, events ...fakeEvent) *desk {
	t.Helper()
	// The tests hide the user's own rules and packs.
	t.Setenv("HUNKYARD_PREFERENCES_HOME", t.TempDir())
	d := &desk{t: t, repository: startRepository(t), agent: startAgent(t, "codex")}
	base := d.repository.commit(map[string]string{"cart.go": "package cart\n"})
	head := d.repository.commit(map[string]string{"cart.go": "package cart\n\nvar total = 1\n"})
	if len(events) == 0 {
		events = []fakeEvent{{"E1", "hubot", "octocat", time.Now()}}
	}
	pull := requestedPull(101, events...)
	pull.Head, pull.Base, pull.MergeBase, pull.Additions = head, base, base, 2
	d.github = startGitHub(t, fakeGitHub{Pulls: []*fakePull{pull}})
	d.home = switchedOn(t, time.Now().Add(-time.Hour), options)
	chat := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		d.mutex.Lock()
		defer d.mutex.Unlock()
		if d.isChatDown {
			response.WriteHeader(http.StatusTooManyRequests)
			return
		}
		var message struct{ Text string }
		_ = json.NewDecoder(request.Body).Decode(&message)
		d.messages, d.arrivedAt = append(d.messages, message.Text), append(d.arrivedAt, time.Now())
	}))
	t.Cleanup(chat.Close)
	if err := tools.SetWebhook(tools.File(d.home), chat.URL); err != nil {
		t.Fatal(err)
	}
	return d
}

// run is what cron does.
func (d *desk) run() {
	d.t.Helper()
	if _, err := Poll(context.Background(), d.home, time.Now()); err != nil {
		d.t.Fatal(err)
	}
	if err := Work(context.Background(), d.home); err != nil && !d.isChatDown {
		d.t.Fatal(err)
	}
	if left, _ := filepath.Glob(filepath.Join(folderIn(d.home), "checkouts", "*")); len(left) != 0 {
		d.t.Errorf("left checkouts %q", left)
	}
}

func (d *desk) expect(starts ...string) {
	d.t.Helper()
	var got []string
	for i, message := range d.messages {
		if i < len(starts) && strings.HasPrefix(message, starts[i]+": ") {
			got = append(got, starts[i])
		} else {
			got = append(got, message)
		}
	}
	if !slices.Equal(got, starts) {
		d.t.Errorf("messages %q, want %q", got, starts)
	}
}

func (d *desk) reviews() int { return strings.Count(d.agent.read("asked"), "scope") }

func (d *desk) record() Record {
	d.t.Helper()
	records := recordsIn(d.t, d.home)
	if len(records) != 1 {
		d.t.Fatalf("%d records", len(records))
	}
	return records[0]
}

func (d *desk) change(change func(*Record)) {
	d.t.Helper()
	if err := (store{d.home}).update("example/shop", 101, change); err != nil {
		d.t.Fatal(err)
	}
}

func (d *desk) during(what string) {
	d.t.Setenv("FAKE_DURING_REVIEW", what)
	d.t.Setenv("FAKE_GITHUB", d.github.path)
	d.t.Setenv("FAKE_HOME", d.home)
}

func (d *desk) push() {
	head := d.repository.commit(map[string]string{"cart.go": fmt.Sprintf("package cart\n\nvar total = %d\n", time.Now().UnixNano())})
	d.github.change(func(state *fakeGitHub) { state.Pulls[0].Head = head })
}

func (d *desk) ask(id string) {
	d.github.change(func(state *fakeGitHub) {
		state.Pulls[0].Events = append(state.Pulls[0].Events, fakeEvent{id, "hubot", "octocat", time.Now()})
	})
}

func (d *desk) findsABug() {
	d.agent.answer("findings", findingsJSON(d.t, reported{Path: "cart.go", Line: 3, Kind: "bug", Title: "The total is wrong", Explanation: "It counts twice."}))
}

var posting = map[string]string{tools.ReviewPosts: "on"}

func TestAReviewWithoutProblemsAsksTheUserToApprove(t *testing.T) {
	d := startDesk(t, posting)
	d.github.change(func(state *fakeGitHub) { state.Pulls[0].FailingChecks = []string{"test (linux)"} })
	d.agent.answer("findings", findingsJSON(t, reported{Path: "cart.go", Line: 3, Kind: suggestion, Title: "A clearer name"}))
	d.agent.answer("verdicts", `{"verdicts":[{"number":1,"is_confirmed":true,"stops_deployment":false,"duplicate_of":0}]}`)
	d.run()
	d.run()
	d.expect("Ready to approve")
	for _, part := range []string{"#101 Add delivery transport", "https://github.com/example/shop/pull/101", "example/shop", "@hubot", "test (linux)", "A clearer name"} {
		if !strings.Contains(d.messages[0], part) {
			t.Errorf("%q is not in %q", part, d.messages[0])
		}
	}
	if len(d.github.reviews()) != 0 || d.reviews() != 1 {
		t.Errorf("%d posts, %d reviews", len(d.github.reviews()), d.reviews())
	}
}

func TestAProblemRequestsChanges(t *testing.T) {
	d := startDesk(t, posting)
	d.findsABug()
	d.run()
	d.expect("Changes requested")
	reviews := d.github.reviews()
	if len(reviews) != 1 || reviews[0].By != "octocat" || !strings.Contains(d.record().PostedReview, "The total is wrong") || !strings.Contains(d.messages[0], "The total is wrong") {
		t.Errorf("%+v, %+v", reviews, d.record())
	}
}

func TestAProblemInAnEarlierCommentGetsNoSecondComment(t *testing.T) {
	d := startDesk(t, posting)
	d.github.change(func(state *fakeGitHub) {
		state.Pulls[0].LineComments = []fakeLineComment{{fakeComment{"C2", "octocat", "Every item is counted twice here.", time.Now()}, "cart.go", 3}}
		state.Pulls[0].Comments = []fakeComment{{"C1", "hubot", "Nice work.", time.Now().Add(-time.Hour)}}
		state.Pulls[0].Reviews = []fakeReview{
			{By: "hubot", Text: "", State: "APPROVED", At: time.Now()},
			{By: "hubot", Text: "A withdrawn review.", State: "DISMISSED", At: time.Now()},
		}
	})
	d.agent.answer("findings", findingsJSON(t,
		reported{Path: "cart.go", Line: 3, Kind: bug, Title: "The total is wrong", Explanation: "It counts twice."},
		reported{Path: "cart.go", Line: 3, Kind: bug, Title: "The tax is lost", Explanation: "It is never added."}))
	d.agent.answer("verdicts", `{"verdicts":[{"number":1,"is_confirmed":true,"stops_deployment":true,"duplicate_of":0,"raised_in":2},
		{"number":2,"is_confirmed":true,"stops_deployment":true,"duplicate_of":0,"raised_in":9}]}`)
	d.run()
	d.expect("Changes requested")

	check := d.agent.read("prompt-verdicts")
	for text, isIncluded := range map[string]bool{`1. @hubot: "Nice work."`: true, `2. @octocat on cart.go:3: "Every item is counted twice here."`: true, "withdrawn": false} {
		if strings.Contains(check, text) != isIncluded {
			t.Errorf("%q in the second look: %v", text, !isIncluded)
		}
	}
	if strings.Contains(d.agent.read("prompt-findings"), "counted twice here") {
		t.Error("the readers were told what others found")
	}
	reviews := d.github.reviews()
	var sent sentReview
	if err := json.Unmarshal([]byte(reviews[len(reviews)-1].Payload), &sent); err != nil {
		t.Fatal(err)
	}
	if len(sent.Comments) != 1 || !strings.Contains(sent.Comments[0].Body, "The tax is lost") {
		t.Errorf("%+v", sent.Comments)
	}
	if !strings.Contains(sent.Body, "- `cart.go:3`: The total is wrong ([comment](https://github.com/example/shop/pull/101#C2))") {
		t.Errorf("%q", sent.Body)
	}
	if !strings.Contains(d.messages[0], "The total is wrong (already in a comment)") {
		t.Errorf("%q", d.messages[0])
	}
}

func TestATrialWritesNothingToGitHub(t *testing.T) {
	d := startDesk(t, nil)
	d.findsABug()
	d.run()
	d.expect("Trial, nothing posted")
	if len(d.github.reviews()) != 0 {
		t.Errorf("%+v", d.github.reviews())
	}
	for _, call := range d.github.calls() {
		if strings.Contains(call, "--method") {
			t.Errorf("call %q", call)
		}
	}
}

func TestTwentyRequestsGiveOneReview(t *testing.T) {
	var events []fakeEvent
	for i := range 20 {
		events = append(events, fakeEvent{fmt.Sprintf("E%d", i), "hubot", "octocat", time.Now()})
	}
	d := startDesk(t, posting, events...)
	d.run()
	d.expect("Ready to approve")
}

func TestAskingAgain(t *testing.T) {
	d := startDesk(t, posting)
	d.run()
	d.ask("E2")
	d.run()
	d.ask("E3")
	d.run()
	d.expect("Ready to approve", "Asked again, nothing changed")
	d.push()
	d.ask("E4")
	d.run()
	d.expect("Ready to approve", "Asked again, nothing changed", "Ready to approve")
}

func TestAskingYourselfAgainReviewsTheSameCommitAgain(t *testing.T) {
	d := startDesk(t, posting, fakeEvent{"E1", "octocat", "octocat", time.Now()})
	d.findsABug()
	for i := range 3 {
		if i > 0 {
			d.github.change(func(state *fakeGitHub) {
				state.Pulls[0].Events = append(state.Pulls[0].Events, fakeEvent{fmt.Sprintf("E%d", i+1), "octocat", "octocat", time.Now()})
			})
		}
		d.run()
		d.run()
	}
	d.expect("Changes requested", "Changes requested", "Changes requested")
	if d.reviews() != 3 || len(d.github.reviews()) != 3 {
		t.Errorf("%d reviews, %d posts", d.reviews(), len(d.github.reviews()))
	}
}

func TestAnEarlierReviewOfTheCommitDoesNotHideALostOne(t *testing.T) {
	d := startDesk(t, posting)
	d.findsABug()
	d.run()
	d.change(func(record *Record) {
		record.add(Request{ID: "E2", Kind: Requested, Repository: record.Repository, Number: record.Number, Title: record.Title, URL: record.URL, Head: record.Head, Account: "octocat", By: "octocat", At: time.Now()}, time.Now())
		record.Posting = &Posting{Account: "octocat", Head: record.Head, Mark: "another"}
	})
	d.run()
	d.expect("Changes requested", "Changes requested")
	if posts := len(d.github.reviews()); posts != 2 {
		t.Errorf("%d posts", posts)
	}
}

func TestAnUnconfirmedProblemIsLookedAtBeforeApproving(t *testing.T) {
	d := startDesk(t, posting)
	d.findsABug()
	d.agent.answer("verdicts", `{"verdicts":[{"number":1,"is_confirmed":false,"stops_deployment":true}]}`)
	d.run()
	d.expect("Look before you approve")
	if len(d.github.reviews()) != 0 || !strings.Contains(d.messages[0], "The total is wrong") {
		t.Errorf("%d posts, %q", len(d.github.reviews()), d.messages[0])
	}
}

func TestRequestsDuringAReviewAreAnsweredByIt(t *testing.T) {
	d := startDesk(t, posting)
	d.during("ask")
	d.run()
	d.expect("Ready to approve")
	if d.reviews() != 1 {
		t.Errorf("%d reviews", d.reviews())
	}
}

func TestAPushDuringAReviewStartsItOnceMore(t *testing.T) {
	d := startDesk(t, posting)
	d.findsABug()
	t.Setenv("FAKE_NEW_HEAD", d.repository.commit(map[string]string{"cart.go": "package cart\n\nvar total = 3\n"}))
	d.during("push")
	d.run()
	d.expect("Changes requested")
	if d.reviews() != 2 || len(d.github.reviews()) != 1 || !strings.Contains(d.github.reviews()[0].Payload, os.Getenv("FAKE_NEW_HEAD")) {
		t.Errorf("%d reviews, posted %+v", d.reviews(), d.github.reviews())
	}
}

func TestAnAuthorWhoKeepsPushingStillGetsAReview(t *testing.T) {
	d := startDesk(t, posting)
	d.findsABug()
	d.change(func(record *Record) { record.Pushes = 1 })
	reviewed := d.repository.git("rev-parse", "HEAD")
	t.Setenv("FAKE_NEW_HEAD", d.repository.commit(map[string]string{"cart.go": "package cart\n\nvar total = 3\n"}))
	d.during("push")
	d.run()
	d.expect("Changes requested")
	if posted := d.github.reviews(); len(posted) != 1 || !strings.Contains(posted[0].Payload, reviewed) || !strings.Contains(d.messages[0], "newer commits") {
		t.Errorf("posted %+v, message %q", posted, d.messages)
	}
}

func TestNothingIsPostedOnceClosedOrHeld(t *testing.T) {
	for during, message := range map[string]string{"close": "", "hold": "Review on hold"} {
		t.Run(during, func(t *testing.T) {
			d := startDesk(t, posting)
			d.findsABug()
			d.agent.answer("intents", `{"intents":["hold"]}`)
			d.during(during)
			d.run()
			if message == "" {
				d.expect()
			} else {
				d.expect(message)
			}
			if len(d.github.reviews()) != 0 || d.record().State != Idle {
				t.Errorf("posted %+v, %s", d.github.reviews(), d.record().State)
			}
		})
	}
}

func TestAMentionThatAsksForNoReviewIsIgnored(t *testing.T) {
	d := startDesk(t, posting, fakeEvent{"E1", "hubot", "someone", time.Now()})
	d.github.change(func(state *fakeGitHub) {
		state.Pulls[0].Comments = []fakeComment{{"C1", "hubot", "Thanks @octocat", time.Now()}}
	})
	d.agent.answer("intents", `{"intents":["other"]}`)
	d.run()
	d.expect()
	if d.reviews() != 0 || d.record().State != Idle {
		t.Errorf("%d reviews, %s", d.reviews(), d.record().State)
	}
}

func TestATooLargePullRequestIsNotReviewed(t *testing.T) {
	d := startDesk(t, map[string]string{tools.ReviewLargest: "100"})
	d.github.change(func(state *fakeGitHub) { state.Pulls[0].Additions = 101 })
	d.run()
	d.expect("Review failed")
	if d.reviews() != 0 || !strings.Contains(d.messages[0], "101") {
		t.Errorf("%d reviews, %q", d.reviews(), d.messages)
	}
}

func TestADailyLimitWaitsUntilTomorrow(t *testing.T) {
	for name, limit := range map[string]struct {
		daily   string
		reviews int
	}{"for everything": {"1", 1}, "for one pull request": {"100", 20}} {
		t.Run(name, func(t *testing.T) {
			d := startDesk(t, map[string]string{tools.ReviewDaily: limit.daily})
			d.change(func(record *Record) { record.ReviewedAt = slices.Repeat([]time.Time{time.Now()}, limit.reviews) })
			d.run()
			d.run()
			d.expect("Waiting until tomorrow")
			if until := time.Until(d.record().NotBefore); d.reviews() != 0 || until <= 0 || until > 25*time.Hour {
				t.Errorf("%d reviews, waits %s", d.reviews(), until)
			}
		})
	}
}

func TestAFailureIsTriedThreeTimes(t *testing.T) {
	d := startDesk(t, posting)
	d.agent.answer("failure", "it crashed")
	for try := range 3 {
		if len(d.messages) != 0 {
			t.Errorf("a message before try %d: %q", try+1, d.messages)
		}
		d.run()
		d.change(func(record *Record) { record.NotBefore = time.Time{} })
	}
	d.run()
	d.expect("Review failed")
	if d.record().State != Idle {
		t.Errorf("%+v", d.record())
	}
}

func TestOfflineAndSignedOutDoNotCount(t *testing.T) {
	for failure, message := range map[string]string{"dns error": "", "401 Unauthorized": "Sign in again", "usage limit reached": "Usage limit reached"} {
		t.Run(failure, func(t *testing.T) {
			d := startDesk(t, posting)
			d.agent.answer("failure", failure)
			for range 4 {
				d.run()
				if wait := time.Until(d.record().NotBefore); wait < 25*time.Minute || wait > 31*time.Minute {
					t.Errorf("waits %s", wait)
				}
				d.change(func(record *Record) { record.NotBefore = time.Time{} })
			}
			if message == "" {
				d.expect()
			} else {
				d.expect(message)
			}
			if record := d.record(); record.Tries != 0 || len(record.ReviewedAt) != 0 {
				t.Errorf("%d tries, reviewed at %v", record.Tries, record.ReviewedAt)
			}
			if err := os.Remove(filepath.Join(d.agent.folder, "failure")); err != nil {
				t.Fatal(err)
			}
			d.run()
			if last := d.messages[len(d.messages)-1]; !strings.HasPrefix(last, "Ready to approve") {
				t.Errorf("after it works again: %q", last)
			}
		})
	}
}

func TestASignedOutGitHubAccountIsToldOnce(t *testing.T) {
	d := startDesk(t, posting)
	d.github.change(func(state *fakeGitHub) { state.Tokens = map[string]string{"octocat": "token-octocat"} })
	d.run()
	d.run()
	told := slices.DeleteFunc(slices.Clone(d.messages), func(message string) bool { return !strings.HasPrefix(message, "Sign in again") })
	if len(told) != 1 || !strings.Contains(told[0], "octocat-work") || !strings.Contains(told[0], "gh auth login") {
		t.Errorf("%q", d.messages)
	}
}

func TestAChatThatIsDownRepeatsNoReview(t *testing.T) {
	d := startDesk(t, posting)
	d.findsABug()
	d.isChatDown = true
	d.run()
	d.isChatDown = false
	d.run()
	d.expect("Changes requested")
	if d.reviews() != 1 || len(d.github.reviews()) != 1 {
		t.Errorf("%d reviews, %d posts", d.reviews(), len(d.github.reviews()))
	}
}

func TestMessagesKeepTheirDistance(t *testing.T) {
	d := startDesk(t, posting)
	d.github.change(func(state *fakeGitHub) {
		second := *state.Pulls[0]
		second.Number, second.Events = 102, []fakeEvent{{"F1", "hubot", "octocat", time.Now()}}
		state.Pulls = append(state.Pulls, &second)
	})
	d.run()
	if len(d.arrivedAt) != 2 || d.arrivedAt[1].Sub(d.arrivedAt[0]) < 1900*time.Millisecond {
		t.Errorf("arrived at %v", d.arrivedAt)
	}
}

func TestACrashedReviewRunsAgain(t *testing.T) {
	d := startDesk(t, posting)
	if _, err := Poll(context.Background(), d.home, time.Now()); err != nil {
		t.Fatal(err)
	}
	d.change(func(record *Record) { record.start() })
	if err := os.MkdirAll(filepath.Join(folderIn(d.home), "checkouts", "pull-crashed"), 0o700); err != nil {
		t.Fatal(err)
	}
	d.run()
	d.expect("Ready to approve")
}

func TestOnlyOneWorkerRuns(t *testing.T) {
	d := startDesk(t, posting)
	unlock, err := config.TryLockFile(filepath.Join(d.home, ".hunkyard", "locks", "review-requests-worker.lock"))
	if err != nil || unlock == nil {
		t.Fatal(err)
	}
	defer unlock()
	d.run()
	d.expect()
	if d.reviews() != 0 {
		t.Errorf("%d reviews", d.reviews())
	}
}

func TestAReviewWhoseAnswerWasLostIsNotRepeated(t *testing.T) {
	d := startDesk(t, posting)
	d.findsABug()
	d.github.change(func(state *fakeGitHub) { state.LosesReviews = true })
	d.run()
	d.expect()
	// A second run could find something else, while the first review stands.
	d.agent.answer("findings", `{"findings":[]}`)
	d.github.change(func(state *fakeGitHub) { state.LosesReviews = false })
	d.change(func(record *Record) {
		record.NotBefore = time.Time{}
		earlier := record.Waiting[0]
		earlier.ID, earlier.Account, earlier.At = "E0", "octocat-work", earlier.At.Add(-time.Minute)
		record.add(earlier, time.Now())
	})
	d.run()
	d.expect("Changes requested")
	if posts := d.github.reviews(); len(posts) != 1 || d.reviews() != 1 || d.record().PostedReview != posts[0].Text {
		t.Errorf("%d reviews, posted %+v, kept %q", d.reviews(), posts, d.record().PostedReview)
	}
}

func TestTheAccountThatWasAskedPosts(t *testing.T) {
	d := startDesk(t, posting, fakeEvent{"E1", "hubot", "octocat-work", time.Now()})
	d.findsABug()
	d.run()
	d.expect("Changes requested")
	if reviews := d.github.reviews(); len(reviews) != 1 || reviews[0].By != "octocat-work" {
		t.Errorf("%+v", reviews)
	}
}

func TestAReviewThatNeverArrivedIsDoneAgain(t *testing.T) {
	d := startDesk(t, posting)
	d.findsABug()
	d.github.change(func(state *fakeGitHub) { state.LosesReviews = true })
	d.run()
	d.github.change(func(state *fakeGitHub) { state.LosesReviews, state.Pulls[0].Reviews = false, nil })
	d.change(func(record *Record) { record.NotBefore = time.Time{} })
	d.run()
	d.expect("Changes requested")
	if d.reviews() != 2 || len(d.github.reviews()) != 1 {
		t.Errorf("%d reviews, %d posts", d.reviews(), len(d.github.reviews()))
	}
}

func TestNewerCommitsAreNotReadyToApprove(t *testing.T) {
	d := startDesk(t, posting)
	d.change(func(record *Record) { record.Pushes = 1 })
	t.Setenv("FAKE_NEW_HEAD", d.repository.commit(map[string]string{"cart.go": "package cart\n\nvar total = 3\n"}))
	d.during("push")
	d.run()
	d.expect("New commits since my review")
	if strings.Contains(d.messages[0], "Approve it") {
		t.Errorf("message %q", d.messages[0])
	}
}

func TestACredentialStaysOutOfTheChat(t *testing.T) {
	d := startDesk(t, nil)
	d.agent.answer("findings", findingsJSON(t, reported{Path: "cart.go", Line: 3, Kind: "security", Title: "It logs token=abcdefghijklmnop123456", Explanation: "Everybody can read the log."}))
	d.run()
	d.expect("Trial, nothing posted")
	if strings.Contains(d.messages[0], "abcdefghijklmnop") {
		t.Errorf("message %q", d.messages[0])
	}
}

func TestAnAgentProblemIsToldOnceTheChatWorks(t *testing.T) {
	d := startDesk(t, posting)
	d.agent.answer("failure", "usage limit reached")
	d.isChatDown = true
	d.run()
	if record := d.record(); record.State != Queued || record.NotBefore.IsZero() {
		t.Errorf("record %+v", record)
	}
	d.isChatDown = false
	d.change(func(record *Record) { record.NotBefore = time.Time{} })
	d.run()
	d.expect("Usage limit reached")
}

func TestATooLargeDiffIsToldAtOnce(t *testing.T) {
	d := startDesk(t, posting)
	head := d.repository.commit(map[string]string{"cart.go": "package cart\n" + strings.Repeat("// "+strings.Repeat("long ", 200)+"\n", diffLimit/1000)})
	d.github.change(func(state *fakeGitHub) { state.Pulls[0].Head = head })
	d.run()
	d.expect("Review failed")
	if d.record().State != Idle || !strings.Contains(d.messages[0], "20 MB") {
		t.Errorf("state %s, message %q", d.record().State, d.messages)
	}
}

func TestTheMessageTellsWhatWasNotRead(t *testing.T) {
	d := startDesk(t, posting)
	head := d.repository.commit(map[string]string{"corpus.json": strings.Repeat(strings.Repeat("A", 1000)+"\n", 100)})
	d.github.change(func(state *fakeGitHub) { state.Pulls[0].Head = head })
	d.run()
	d.expect("Ready to approve")
	if !strings.Contains(d.messages[0], "only looked at the start of `corpus.json`") {
		t.Errorf("message %q", d.messages)
	}
	if text := fileList([]string{"a", "b", "c", "d", "e", "f", "g"}); text != "`a`, `b`, `c`, `d`, `e` and 2 more" {
		t.Errorf("%q", text)
	}
}

func TestSwitchingOffDropsWhatWaits(t *testing.T) {
	d := startDesk(t, posting)
	if _, err := Poll(context.Background(), d.home, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := Stop(d.home); err != nil {
		t.Fatal(err)
	}
	if err := CountFrom(d.home, []string{"octocat"}, time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	d.run()
	d.expect()
}
