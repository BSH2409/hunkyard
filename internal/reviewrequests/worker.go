package reviewrequests

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/discussion"
	"github.com/BSH2409/hunkyard/internal/preferences"
	"github.com/BSH2409/hunkyard/internal/tools"
	"github.com/BSH2409/hunkyard/internal/webhook"
)

const (
	reviewTimeout   = 30 * time.Minute
	timePerLine     = 60 * time.Millisecond // 100,000 lines get two hours
	costlyRun       = 5 * time.Minute
	retryDelay      = 30 * time.Minute
	triesPerRequest = 3
	reviewsPerPull  = 20 // in a day
	spaceNeeded     = 2 << 30
	// Google Chat refuses more than about one message in a second.
	messageGap = 2 * time.Second
)

var errDiskFull = errors.New("less than 2 GB of disk space is free")

// errStore marks a failure to read or write Hunkyard's own files.
var errStore = errors.New("keeping the review records")

func storeFailure(err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%w: %w", errStore, err)
}

type worker struct {
	home     string
	store    store
	switches tools.Switches
	agent    agent
	sentAt   time.Time
}

// Work answers what the poller recorded, one pull request at a time and the
// longest waiting first. Only one worker runs on the computer.
func Work(ctx context.Context, home string) error {
	unlock, err := config.TryLockFile(filepath.Join(home, ".hunkyard", "locks", "review-requests-worker.lock"))
	if err != nil || unlock == nil {
		return err
	}
	defer unlock()
	w := &worker{home: home, store: store{home}}
	if err := w.cleanUpAfterCrash(); err != nil {
		return err
	}
	for {
		if w.switches, err = tools.Read(tools.File(home)); err != nil {
			return err
		}
		if !w.switches.IsOn(tools.Claude, tools.ReviewRequests) {
			return dropWork(home)
		}
		w.agent = agentOf(w.switches)
		if err := w.tellSignedOut(); err != nil {
			return err
		}
		due, err := w.store.due(time.Now())
		if err != nil || len(due) == 0 {
			return err
		}
		if err := w.send(due[0]); err != nil {
			return err
		}
		if due[0].State == Idle || time.Now().Before(due[0].NotBefore) {
			continue
		}
		if err := w.answer(ctx, due[0]); err != nil {
			return err
		}
	}
}

// cleanUpAfterCrash clears what a worker that crashed left behind. This one holds the lock,
// so nothing can really be running.
func (w *worker) cleanUpAfterCrash() error {
	if err := os.RemoveAll(filepath.Join(folderIn(w.home), "checkouts")); err != nil {
		return err
	}
	records, err := w.store.all()
	if err != nil {
		return err
	}
	for _, record := range records {
		if record.State == Running {
			if err := w.fail(record, errors.New("the review stopped in the middle"), time.Now()); err != nil {
				return err
			}
		}
	}
	return nil
}

func (w *worker) change(record Record, change func(*Record)) error {
	return w.store.update(record.Repository, record.Number, change)
}

// send posts the messages of a record and then forgets them.
func (w *worker) send(record Record) error {
	for _, message := range record.Unsent {
		if err := w.post(message); err != nil {
			return err
		}
		if err := w.change(record, func(record *Record) { record.Unsent = record.Unsent[1:] }); err != nil {
			return err
		}
	}
	return nil
}

func (w *worker) post(message webhook.Message) error {
	time.Sleep(time.Until(w.sentAt.Add(messageGap)))
	err := webhook.Send(w.switches.Webhook, message)
	w.sentAt = time.Now()
	return err
}

func (w *worker) tellSignedOut() error {
	state, err := readPollState(w.home)
	if err != nil {
		return err
	}
	for _, login := range state.SignedOut {
		if err := w.post(webhook.Message{Status: signInAgain, Title: "GitHub signed out @" + login, Sections: []webhook.Section{
			{Heading: "What I need", Text: "Run `gh auth login` on your computer and sign in as @" + login + ". Review requests for this account wait until then."},
		}}); err != nil {
			return err
		}
		if err := changePollState(w.home, func(state *pollState) {
			state.SignedOut = slices.DeleteFunc(state.SignedOut, func(told string) bool { return told == login })
		}); err != nil {
			return err
		}
	}
	return nil
}

// answer brings one record to its next state. Only a failure to keep the records
// ends the worker.
func (w *worker) answer(ctx context.Context, record Record) error {
	started := time.Now()
	err := w.review(ctx, record)
	switch {
	case err == nil, errors.Is(err, errStore):
		return err
	case errors.Is(err, errOffline) || preferences.HasSleptSince(started):
		return w.wait(record)
	case errors.Is(err, errSignedOut):
		login := record.first().Account
		if err := changePollState(w.home, func(state *pollState) {
			watched := state.Accounts[login]
			if !watched.IsSignedOut {
				state.SignedOut = append(state.SignedOut, login)
			}
			watched.IsSignedOut = true
			state.Accounts[login] = watched
		}); err != nil {
			return err
		}
		return w.wait(record)
	case errors.Is(err, errAgentSignedOut):
		login := map[string]string{"codex": "codex login", "claude": "claude auth login"}[w.agent.host]
		return w.waitForAgent(record, signInAgain, "Run `"+login+"` on your computer. Your review requests wait until then.")
	// A review that itself uses up the limit would do so every time.
	case errors.Is(err, errAgentLimit) && time.Since(started) < costlyRun:
		return w.waitForAgent(record, statusUsageLimit, "Your review requests are tried again every 30 minutes.")
	case errors.Is(err, errTooLarge):
		return w.change(record, func(record *Record) {
			record.Unsent = append(record.Unsent, record.message(reviewFailed, webhook.Section{Heading: "Why", Text: "It is too large: " + err.Error() + ". Review this one yourself."}))
			record.dismiss(time.Now())
		})
	}
	return w.fail(record, err, time.Now().Add(retryDelay))
}

// wait tries again later. The run does not count for the limits of a day.
func (w *worker) wait(record Record) error {
	return w.change(record, func(record *Record) {
		if record.State == Running {
			record.ReviewedAt = record.ReviewedAt[:max(0, len(record.ReviewedAt)-1)]
		}
		record.retry(time.Now().Add(retryDelay))
	})
}

// waitForAgent tells a problem once, and again when the chat did not take it.
func (w *worker) waitForAgent(record Record, status webhook.Status, text string) error {
	if err := w.wait(record); err != nil {
		return err
	}
	state, err := readPollState(w.home)
	if err != nil || state.AgentProblem == status.Label {
		return err
	}
	if err := w.post(webhook.Message{Status: status, Title: "Reviews with " + w.agent.host, Sections: []webhook.Section{{Heading: "What happens now", Text: text}}}); err != nil {
		return err
	}
	return changePollState(w.home, func(state *pollState) { state.AgentProblem = status.Label })
}

func (w *worker) fail(record Record, cause error, tryAgainAt time.Time) error {
	return w.change(record, func(record *Record) {
		if record.Tries++; record.Tries < triesPerRequest {
			record.retry(tryAgainAt)
			return
		}
		reason := harmless(discussion.Redact(cause.Error()), listedLength)
		record.Unsent = append(record.Unsent, record.message(reviewFailed, webhook.Section{Heading: "Why", Text: reason},
			webhook.Section{Heading: "What I need", Text: "I tried three times. Review this one yourself, or ask for the review again."}))
		record.dismiss(time.Now())
	})
}

// review does one run for a record, from the look at what was asked to the message
// that waits to be sent.
//
//nolint:gocyclo // The steps of a run, each of which can end it.
func (w *worker) review(ctx context.Context, record Record) error {
	asked := record.first()
	latest, err := w.latestIntent(ctx, record.Waiting)
	if err != nil {
		return err
	}
	if latest != intentAsks {
		return storeFailure(w.change(record, func(record *Record) { record.dismiss(time.Now()) }))
	}
	signedIn, err := signIn(ctx, asked.Account)
	if err != nil {
		return err
	}
	pull, err := signedIn.pull(ctx, record.Repository, record.Number)
	if err != nil {
		return err
	}
	end := func(change func(*Record)) error { return storeFailure(w.change(record, change)) }
	if record.Posting != nil && pull.IsOpen {
		if hasArrived, err := w.resume(ctx, record, pull); err != nil || hasArrived {
			return err
		}
	}
	switch {
	case !pull.IsOpen:
		return end(func(record *Record) { record.dismiss(time.Now()) })
	case pull.Head == record.HandledHead && !slices.ContainsFunc(record.Waiting, Request.isOwn):
		return end(func(record *Record) {
			if record.RepeatedHead != pull.Head {
				record.Unsent = append(record.Unsent, record.message(nothingChanged,
					webhook.Section{Heading: "Review", Text: "There are no new commits since my last answer, so it still stands."},
					askedBy(asked)))
			}
			record.finish(pull.Head, time.Now())
		})
	case pull.ChangedLines > w.switches.Number(tools.ReviewLargest):
		return end(func(record *Record) {
			record.Unsent = append(record.Unsent, record.message(reviewFailed, webhook.Section{Heading: "Why", Text: fmt.Sprintf(
				"It changes %d lines, and your limit is %d. Review this one yourself, or raise the limit in `hunkyard tools`.", pull.ChangedLines, w.switches.Number(tools.ReviewLargest))}))
			record.finish(pull.Head, time.Now())
		})
	}
	isLimited, err := w.postponeIfLimited(record)
	if err != nil || isLimited {
		return err
	}
	if free, err := freeSpace(w.home); err == nil && free < spaceNeeded {
		return errDiskFull
	}
	if err := end(func(record *Record) {
		record.start()
		record.Title, record.Head = pull.Title, pull.Head
		record.ReviewedAt = append(record.ReviewedAt, time.Now())
	}); err != nil {
		return err
	}

	copied, err := signedIn.checkOut(ctx, w.home, record.Repository, pull)
	if err != nil {
		return err
	}
	defer copied.remove()
	wanted, err := userRulesFor(record.Repository, copied.files)
	if err != nil {
		return err
	}
	if pull.Comments, err = signedIn.comments(ctx, record.Repository, record.Number); err != nil {
		return err
	}
	findings, notRead, err := w.agent.review(ctx, pull, copied, wanted)
	if err != nil {
		return err
	}
	if err := storeFailure(changePollState(w.home, func(state *pollState) { state.AgentProblem = "" })); err != nil {
		return err
	}
	return w.deliver(ctx, signedIn, record, pull, copied, findings, notRead)
}

// latestIntent is what the newest request wants. A reviewer request always asks.
func (w *worker) latestIntent(ctx context.Context, requests []Request) (intent, error) {
	requests = slices.SortedStableFunc(slices.Values(requests), func(a, b Request) int { return a.At.Compare(b.At) })
	var mentions []Request
	for _, request := range requests {
		if request.Kind == Mentioned {
			mentions = append(mentions, request)
		}
	}
	latest := intentOther
	if len(mentions) == 0 {
		if len(requests) > 0 {
			latest = intentAsks
		}
		return latest, nil
	}
	intents, err := w.agent.intentsOf(ctx, mentions)
	if err != nil {
		return intentOther, err
	}
	for _, request := range requests {
		wants := intentAsks
		if request.Kind == Mentioned {
			wants, intents = intents[0], intents[1:]
		}
		if wants != intentOther {
			latest = wants
		}
	}
	return latest, nil
}

func (w *worker) postponeIfLimited(record Record) (bool, error) {
	records, err := w.store.all()
	if err != nil {
		return false, storeFailure(err)
	}
	now := time.Now()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	all, own := 0, 0
	for _, other := range records {
		for _, at := range other.ReviewedAt {
			if at.Before(today) {
				continue
			}
			all++
			if other.Repository == record.Repository && other.Number == record.Number {
				own++
			}
		}
	}
	limit := w.switches.Number(tools.ReviewDaily)
	if all < limit && own < reviewsPerPull {
		return false, nil
	}
	return true, storeFailure(w.change(record, func(record *Record) {
		if !record.IsLimitTold {
			reason := fmt.Sprintf("I did %d reviews today, which is your limit. You can raise it in `hunkyard tools`.", all)
			if own >= reviewsPerPull {
				reason = fmt.Sprintf("I reviewed this pull request %d times today.", own)
			}
			record.Unsent = append(record.Unsent, record.message(statusWaitsForTomorrow, webhook.Section{Heading: "Why", Text: reason}))
		}
		record.IsLimitTold = true
		record.retry(today.AddDate(0, 0, 1))
	}))
}

func userRulesFor(repository string, files []string) (userRules, error) {
	store, err := preferences.Open(preferences.Config{})
	if err != nil {
		return userRules{}, fmt.Errorf("reading your preferences: %w", err)
	}
	rules, err := store.ReviewRules(repository, files)
	if err != nil {
		return userRules{}, fmt.Errorf("reading your preferences: %w", err)
	}
	return userRules{Rules: rules, Topics: store.ReviewTopics(repository, files), rulesOf: store.TopicRules}, nil
}

// deliver looks again at what happened during the review before it posts.
func (w *worker) deliver(ctx context.Context, signedIn account, record Record, reviewed pullRequest, copied checkout, findings []Finding, notRead gaps) error {
	records, err := w.store.all()
	if err != nil {
		return storeFailure(err)
	}
	at := slices.IndexFunc(records, func(now Record) bool { return now.Repository == record.Repository && now.Number == record.Number })
	if at < 0 {
		return nil // The user deleted the records.
	}
	latest, err := w.latestIntent(ctx, records[at].Next)
	if err != nil {
		return err
	}
	pull, err := signedIn.pull(ctx, record.Repository, record.Number)
	if err != nil {
		return err
	}
	switches, err := tools.Read(tools.File(w.home))
	if err != nil {
		return storeFailure(err)
	}
	hasNewCommits := pull.Head != reviewed.Head
	switch {
	case !pull.IsOpen || !switches.IsOn(tools.Claude, tools.ReviewRequests):
		return storeFailure(w.change(record, func(record *Record) { record.dismiss(time.Now()) }))
	case latest == intentHold:
		return storeFailure(w.change(record, func(record *Record) {
			record.Unsent = append(record.Unsent, record.message(onHold, webhook.Section{Heading: "Review", Text: "Somebody asked to wait while I was reviewing, so I posted nothing. Another request starts it again."}))
			record.dismiss(time.Now())
		}))
	case hasNewCommits && record.Pushes == 0:
		return storeFailure(w.change(record, func(record *Record) {
			record.Pushes++
			record.Head = pull.Head
			record.retry(time.Time{})
		}))
	}
	return w.conclude(ctx, signedIn, record, reviewed, pull, copied, findings, notRead, switches.IsOptionOn(tools.ReviewPosts))
}

// conclude posts the review when posts is on, and leaves the message to send.
func (w *worker) conclude(ctx context.Context, signedIn account, record Record, reviewed, pull pullRequest, copied checkout, findings []Finding, notRead gaps, posts bool) error {
	var notes []string
	status := readyToApprove
	if len(notRead.unread) > 0 {
		status = partlyReviewed
		notes = append(notes, fmt.Sprintf("I did not get through all of it. Look at %s yourself.", fileList(notRead.unread)))
	}
	if len(notRead.data) > 0 {
		notes = append(notes, fmt.Sprintf("I only looked at the start of %s, which seems to be recorded data or generated code.", fileList(notRead.data)))
	}
	if !slices.ContainsFunc(findings, Finding.isBlocking) {
		if status == readyToApprove && slices.ContainsFunc(findings, Finding.isDoubtfulProblem) {
			status = lookFirst
		}
		return w.finish(record, status, reviewed.Head, pull, findings, "", notes)
	}
	if !posts {
		return w.finish(record, trial, reviewed.Head, pull, findings, "", notes)
	}
	mark := strings.ToLower(rand.Text())
	if err := storeFailure(w.change(record, func(record *Record) {
		record.Findings, record.Posting = findings, &Posting{Account: signedIn.login, Head: reviewed.Head, Mark: mark}
	})); err != nil {
		return err
	}
	posted, withheld, err := signedIn.requestChanges(ctx, record.Repository, record.Number, reviewed, copied, findings, mark)
	if err != nil {
		return err
	}
	status = changesRequested
	if posted == "" {
		status = reviewFailed
	}
	if withheld > 0 {
		notes = append(notes, fmt.Sprintf("I kept %d findings off GitHub, because they seem to have a credential in them. See `hunkyard tools reviews`.", withheld))
	}
	return w.finish(record, status, reviewed.Head, pull, findings, posted, notes)
}

// resume finishes a run whose review reached GitHub without an answer. When it did
// not arrive, the pull request is reviewed again.
func (w *worker) resume(ctx context.Context, record Record, pull pullRequest) (hasArrived bool, err error) {
	signedIn, err := signIn(ctx, record.Posting.Account)
	if err != nil {
		return false, err
	}
	posted, hasArrived, err := signedIn.arrived(ctx, record.Repository, record.Number, record.Posting.Mark)
	if err != nil {
		return false, err
	}
	if !hasArrived {
		return false, storeFailure(w.change(record, func(record *Record) { record.Posting = nil }))
	}
	return true, w.finish(record, changesRequested, record.Posting.Head, pull, record.Findings, posted, nil)
}

func (w *worker) finish(record Record, status webhook.Status, head string, pull pullRequest, findings []Finding, posted string, notes []string) error {
	return storeFailure(w.change(record, func(now *Record) {
		now.Findings, now.PostedReview = findings, posted
		now.Unsent = append(now.Unsent, now.resultMessage(status, record.first(), head, findings, pull, notes))
		if now.State != Running {
			// Nothing ran, so what waits can be about newer commits.
			now.Next = now.Waiting
		}
		now.finish(head, time.Now())
	}))
}
