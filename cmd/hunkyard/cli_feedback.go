package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"github.com/BSH2409/hunkyard/internal/clicmd"
	"github.com/BSH2409/hunkyard/internal/daemon"
	"github.com/BSH2409/hunkyard/internal/feedback"
	"github.com/BSH2409/hunkyard/internal/session"
	"github.com/BSH2409/hunkyard/internal/strictjson"
)

// errReviewPaused means the review's daemon paused after idle_pause_minutes;
// `hunkyard --session ID` resumes it.
var errReviewPaused = errors.New("review is paused")

// lookupSession and pausedPollInterval are variables so tests can stand in
// for a daemon that pauses and comes back. The lookup only reads the session
// file: a health probe would delete the entry of a daemon too busy to answer.
// A crashed daemon's leftover entry fails at the request, and a follow
// waiter retries only when a different daemon run is registered.
var (
	lookupSession = func(key string) (daemon.SessionEntry, bool) {
		entry, err := daemon.ReadSessionFile(key)
		return entry, err == nil
	}
	pausedPollInterval = 5 * time.Second
	readyPollInterval  = 500 * time.Millisecond
	// resumeInitWaits bounds how long a follow waiter lets a resumed daemon
	// answer 503 while it initializes (about 30s at readyPollInterval).
	resumeInitWaits = 60
)

// errReviewClosed means the review's daemon has ended after an approval, or
// stopped with published feedback still queued; reviewClosedState says which.
var errReviewClosed = errors.New("review is closed")

// closedReview is what the feedback queue on disk says about a review whose
// daemon is gone.
type closedReview struct {
	approved bool
	pending  int
}

// reviewClosedState reads the queue of a review that is neither running nor
// paused. It reports a closed review only when that review was approved or
// still holds unacknowledged feedback; any other stopped review is simply
// not running.
func reviewClosedState(key string) (closedReview, bool) {
	dir, err := daemon.ReviewDir(key)
	if err != nil {
		return closedReview{}, false
	}
	if _, err := os.Lstat(filepath.Join(dir, "feedback", "state.json")); err != nil {
		return closedReview{}, false
	}
	store, err := feedback.Open(dir)
	if err != nil {
		return closedReview{}, false
	}
	disposition, pending, err := store.LatestDisposition()
	if err != nil || (disposition != "approve" && pending == 0) {
		return closedReview{}, false
	}
	return closedReview{approved: disposition == "approve", pending: pending}, true
}

// reportClosed tells an await caller the review's daemon has ended: after an
// approval nothing is left to do; feedback still queued is delivered by
// reopening the review.
func reportClosed(out io.Writer, key string, closed closedReview, jsonOutput bool) error {
	command := "hunkyard --session " + key
	result := map[string]any{"status": "closed", "review_id": key, "approved": closed.approved, "pending": closed.pending}
	text := fmt.Sprintf("Review %s was approved and has closed. Nothing is waiting.\n", key)
	if closed.pending > 0 {
		result["command"] = command
		text = fmt.Sprintf("Review %s has closed with %d published batch(es) waiting. Reopen it to receive them with: %s\n", key, closed.pending, command)
	}
	if jsonOutput {
		encoded, _ := json.Marshal(result)
		_, err := fmt.Fprintln(out, string(encoded))
		return err
	}
	_, err := fmt.Fprint(out, text)
	return err
}

// liveDaemonOrWaitForResume finds the review's live daemon. A paused review (its marker
// is in the review folder) is not an error: a follow waiter keeps polling
// until the review resumes; a one-shot caller gets errReviewPaused. A review
// that is neither live nor paused stopped for good: errReviewClosed when it
// was approved or still holds published feedback.
func liveDaemonOrWaitForResume(ctx context.Context, key string, follow bool) (daemon.SessionEntry, error) {
	for {
		if entry, alive := lookupSession(key); alive {
			return entry, nil
		}
		if _, paused := session.PausedReviewDir(key); !paused {
			if _, closed := reviewClosedState(key); closed {
				return daemon.SessionEntry{}, errReviewClosed
			}
			return daemon.SessionEntry{}, fmt.Errorf("review session %s is not running", key)
		}
		if !follow {
			return daemon.SessionEntry{}, errReviewPaused
		}
		select {
		case <-ctx.Done():
			return daemon.SessionEntry{}, ctx.Err()
		case <-time.After(pausedPollInterval):
		}
	}
}

// sameDaemon reports whether two session entries name the same daemon run.
func sameDaemon(a, b daemon.SessionEntry) bool {
	return a.PID == b.PID && a.Port == b.Port && a.StartedAt == b.StartedAt
}

// reportPaused tells a one-shot await caller the review is paused.
func reportPaused(out io.Writer, key string, jsonOutput bool) error {
	command := "hunkyard --session " + key
	if jsonOutput {
		encoded, _ := json.Marshal(map[string]string{"status": "paused", "review_id": key, "command": command})
		_, err := fmt.Fprintln(out, string(encoded))
		return err
	}
	_, err := fmt.Fprintf(out, "Review %s is paused. Resume it with: %s\n", key, command)
	return err
}

func runFeedback(args []string) {
	ctx, stop := signal.NotifyContext(context.Background(), daemon.ShutdownSignals()...)
	defer stop()
	clicmd.Exit(feedbackCommand(ctx, args, os.Stdout))
}

// reportPending tells an await caller the review is still open, and how to
// keep waiting without paying a model call per bounded wait.
func reportPending(out io.Writer, key string, content []byte, jsonOutput bool) error {
	if jsonOutput {
		_, err := fmt.Fprintln(out, string(feedback.PendingResult(content, key)))
		return err
	}
	_, err := fmt.Fprintf(out, "Review pending: feedback is not published yet. Run this once in the background and wait for it to finish (do not poll or loop; every repeated wait costs a model call):\n%s\n", feedback.AwaitCommand(key))
	return err
}

// feedbackUsage is the one-line usage shared by the error and the help text.
const feedbackUsage = "usage: hunkyard feedback <await|learn|ack> --session ID [--once] [--timeout 45s] [--max-wait 9m] [--batch ID] [--decisions FILE] [--json]"

// defaultMaxWait ends a following wait with a pending result before Claude
// Code stops a background command (at 10 minutes, with SIGTERM), so the agent
// gets a completed task with the command to run next instead of a killed one.
const defaultMaxWait = 9 * time.Minute

//nolint:gocyclo // The flat bridge dispatcher validates owner, batch, timeout, and decision flags together.
func feedbackCommand(ctx context.Context, args []string, out io.Writer) error {
	if len(args) == 0 {
		return errors.New(feedbackUsage)
	}
	action := args[0]
	flags := flag.NewFlagSet("feedback "+action, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	key := flags.String("session", "", "review session ID")
	timeout := flags.Duration("timeout", 45*time.Second, "maximum wait per request")
	followFlag := flags.Bool("follow", false, "keep waiting until feedback is published (the await default)")
	once := flags.Bool("once", false, "wait one request and print pending when it times out (await only)")
	maxWait := flags.Duration("max-wait", defaultMaxWait, "total wait before a following await prints pending (0: no limit)")
	decisionsFile := flags.String("decisions", "", "Local JSON classification file")
	batch := flags.String("batch", "", "publication batch ID")
	jsonOutput := flags.Bool("json", false, "structured output")
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if flags.NArg() != 0 || !daemon.ValidSessionKey(*key) {
		return fmt.Errorf("provide a valid --session ID")
	}
	if *timeout <= 0 || *timeout > 45*time.Second {
		return fmt.Errorf("timeout must be greater than zero and at most 45s")
	}
	if *followFlag && action != "await" {
		return fmt.Errorf("--follow is only supported for await")
	}
	if *once && action != "await" {
		return fmt.Errorf("--once is only supported for await")
	}
	if *once && *followFlag {
		return fmt.Errorf("--once and --follow cannot be combined")
	}
	set := map[string]bool{}
	flags.Visit(func(f *flag.Flag) { set[f.Name] = true })
	if set["max-wait"] && (action != "await" || *once) {
		return fmt.Errorf("--max-wait is only supported for a following await")
	}
	if *maxWait < 0 {
		return fmt.Errorf("--max-wait must not be negative")
	}
	// An await keeps waiting until feedback is published unless the caller
	// asked for a single bounded wait (--once, or the old --follow=false).
	follow := action == "await" && !*once && (*followFlag || !set["follow"])
	// A following wait ends with a pending result when its budget runs out
	// or it is stopped (Ctrl+C, or a host's time limit), never silently.
	waitCtx := ctx
	if follow && *maxWait > 0 {
		var cancelWait context.CancelFunc
		waitCtx, cancelWait = context.WithTimeout(ctx, *maxWait)
		defer cancelWait()
	}
	// A waiter that starts while the review is paused is handed the resumed
	// daemon, which may still be initializing: it gets the same bounded wait
	// as one that reconnects after a pause.
	_, startedPaused := session.PausedReviewDir(*key)
	entry, err := liveDaemonOrWaitForResume(waitCtx, *key, follow)
	if follow && waitCtx.Err() != nil {
		return reportWaitEnded(out, *key, *jsonOutput)
	}
	if errors.Is(err, errReviewPaused) {
		if action == "await" {
			return reportPaused(out, *key, *jsonOutput)
		}
		return fmt.Errorf("review %s is paused; resume it with: hunkyard --session %s", *key, *key)
	}
	if errors.Is(err, errReviewClosed) {
		return closedResult(out, *key, action, *jsonOutput)
	}
	if err != nil {
		return fmt.Errorf("cannot read review session: %w", err)
	}
	method, path, body := http.MethodGet, "/api/feedback/await?timeout="+url.QueryEscape(timeout.String()), ""
	switch action {
	case "await":
	case "learn":
		if *batch == "" || *decisionsFile == "" {
			return fmt.Errorf("provide --batch ID and --decisions FILE")
		}
		info, err := os.Lstat(*decisionsFile)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() || info.Size() > 2<<20 {
			return fmt.Errorf("invalid preference decision file")
		}
		data, err := os.ReadFile(*decisionsFile)
		if err != nil {
			return err
		}
		var decisions []feedback.PreferenceClassification
		if strictjson.Decode(data, &decisions) != nil {
			return fmt.Errorf("invalid preference decision JSON")
		}
		encoded, err := json.Marshal(map[string]any{"batch_id": *batch, "decisions": decisions})
		if err != nil {
			return err
		}
		method, path, body = http.MethodPost, "/api/feedback/learn", string(encoded)
	case "ack":
		if *batch == "" {
			return fmt.Errorf("provide --batch ID")
		}
		method, path = http.MethodPost, "/api/feedback/ack"
		encoded, _ := json.Marshal(map[string]string{"batch_id": *batch})
		body = string(encoded)
	default:
		return fmt.Errorf("unknown feedback action %q", action)
	}
	initWaitsLeft := 0
	if startedPaused {
		initWaitsLeft = resumeInitWaits
	}
	for {
		requestCtx, cancel := context.WithTimeout(waitCtx, *timeout+5*time.Second)
		resp, err := daemon.OwnerRequest(requestCtx, entry, *key, method, path, strings.NewReader(body))
		if err != nil {
			cancel()
			// A follow waiter rides through a pause: wait for the resume and
			// reconnect to the new daemon. The same daemon failing again is a
			// real error, not a pause.
			if follow && waitCtx.Err() == nil {
				next, resumeErr := liveDaemonOrWaitForResume(waitCtx, *key, true)
				if resumeErr == nil && !sameDaemon(next, entry) {
					entry = next
					initWaitsLeft = resumeInitWaits
					continue
				}
				if errors.Is(resumeErr, errReviewClosed) {
					return closedResult(out, *key, action, *jsonOutput)
				}
			}
			if follow && waitCtx.Err() != nil {
				return reportWaitEnded(out, *key, *jsonOutput)
			}
			// A daemon that closed after an approval during a one-shot wait.
			if _, alive := lookupSession(*key); !alive && action == "await" {
				if _, closed := reviewClosedState(*key); closed {
					return closedResult(out, *key, action, *jsonOutput)
				}
			}
			return err
		}
		content, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
		resp.Body.Close()
		cancel()
		if err != nil {
			if follow && waitCtx.Err() != nil {
				return reportWaitEnded(out, *key, *jsonOutput)
			}
			return err
		}
		// A daemon that just resumed answers 503 until its session is ready;
		// a follow waiter gives it a bounded while rather than giving up. A
		// 503 from the daemon it was already talking to is a real error.
		if resp.StatusCode == http.StatusServiceUnavailable && follow && initWaitsLeft > 0 {
			initWaitsLeft--
			select {
			case <-waitCtx.Done():
				return reportWaitEnded(out, *key, *jsonOutput)
			case <-time.After(readyPollInterval):
			}
			continue
		}
		if resp.StatusCode != 200 && *jsonOutput {
			fmt.Fprintln(out, string(content))
			return fmt.Errorf("feedback request failed (HTTP %d)", resp.StatusCode)
		}
		if resp.StatusCode != 200 {
			return fmt.Errorf("feedback request failed (HTTP %d): %s", resp.StatusCode, strings.TrimSpace(string(content)))
		}
		var result struct {
			Status string `json:"status"`
		}
		if action == "await" || !*jsonOutput {
			if err := json.Unmarshal(content, &result); err != nil {
				return fmt.Errorf("invalid feedback response")
			}
		}
		if follow {
			switch result.Status {
			case "pending":
				continue
			case "published":
			default:
				return fmt.Errorf("invalid feedback response status %q", result.Status)
			}
		}
		if action == "await" && result.Status == "pending" {
			return reportPending(out, *key, content, *jsonOutput)
		}
		_, err = fmt.Fprintln(out, string(content))
		return err
	}
}

// closedResult answers a command on a closed review: await reports it,
// learn and ack need the daemon and say how to reopen it.
func closedResult(out io.Writer, key, action string, jsonOutput bool) error {
	closed, ok := reviewClosedState(key)
	if !ok {
		return fmt.Errorf("cannot read review session: review session %s is not running", key)
	}
	if action == "await" {
		return reportClosed(out, key, closed, jsonOutput)
	}
	return fmt.Errorf("review %s has closed; reopen it with: hunkyard --session %s", key, key)
}

// reportWaitEnded answers a following wait that ran out of --max-wait or was
// stopped before feedback arrived (Ctrl+C, or a host that ends the command at
// its time limit) with the pending result, so the caller is told how to keep
// waiting instead of getting nothing.
func reportWaitEnded(out io.Writer, key string, jsonOutput bool) error {
	pending, _ := json.Marshal(map[string]any{"status": "pending", "session_id": key, "batches": []any{}})
	return reportPending(out, key, pending, jsonOutput)
}
