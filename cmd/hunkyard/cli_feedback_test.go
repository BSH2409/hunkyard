package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/BSH2409/hunkyard/internal/daemon"
	"github.com/BSH2409/hunkyard/internal/feedback"
	"github.com/BSH2409/hunkyard/internal/testutil"
)

func TestFeedbackCLIUsesLaunchingOwner(t *testing.T) {
	key := feedbackCLIServer(t, func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"status": "pending", "batches": []any{}})
	})
	var output bytes.Buffer
	if err := feedbackCommand(context.Background(), []string{"await", "--session", key, "--once", "--timeout", "1ms", "--json"}, &output); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), `"status":"pending"`) {
		t.Fatal("timeout was not pending")
	}
	t.Setenv("HUNKYARD_OWNER_ID", "codex:another-session")
	if err := feedbackCommand(context.Background(), []string{"await", "--session", key, "--once", "--timeout", "1ms", "--json"}, &output); err == nil {
		t.Fatal("another session consumed feedback")
	}
}

const publishedFeedback = `{"status":"published","session_id":"012345abcdef","batches":[{"id":"batch-1","disposition":"request_changes"}],"selected_skills":{},"blocked_skills":{}}`

// An await follows by default: pending responses renew silently and only the
// publication is printed, with its next step, for a caller that passes no flag and
// for an old caller that still passes --follow.
func TestFeedbackCLIAwaitFollowsUntilPublication(t *testing.T) {
	for _, tc := range []struct {
		name     string
		args     []string
		pendings int
	}{
		{"default json", []string{"--json"}, 2},
		{"default text", nil, 2},
		{"follow json", []string{"--follow", "--json"}, 2},
		{"follow text", []string{"--follow"}, 2},
		{"published at once", []string{"--json"}, 0},
		{"explicit timeout keeps following", []string{"--timeout", "1ms", "--json"}, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requests := 0
			key := feedbackCLIServer(t, func(w http.ResponseWriter, r *http.Request) {
				requests++
				if requests <= tc.pendings {
					io.WriteString(w, `{"status":"pending","batches":[]}`)
					return
				}
				io.WriteString(w, publishedFeedback)
			})
			args := append([]string{"await", "--session", key, "--timeout", "1ms"}, tc.args...)
			var output bytes.Buffer
			if err := feedbackCommand(context.Background(), args, &output); err != nil {
				t.Fatal(err)
			}
			if output.String() != string(feedback.WithNextStep([]byte(publishedFeedback), key))+"\n" {
				t.Fatalf("output = %q, want only the publication", output.String())
			}
			if requests != tc.pendings+1 {
				t.Fatalf("requests = %d, want %d", requests, tc.pendings+1)
			}
		})
	}
}

// --once is the bounded single wait: one request, then pending with the
// command to run next. --timeout bounds each request in both modes.
func TestFeedbackCLIAwaitOnceAndTimeout(t *testing.T) {
	const next = "HUNKYARD_OWNER_ID=claude:synthetic hunkyard feedback await --session 012345abcdef --json"
	for _, tc := range []struct {
		name        string
		args        []string
		wantTimeout string
		wantJSON    bool
	}{
		{"once json", []string{"--once", "--json"}, "45s", true},
		{"once text", []string{"--once"}, "45s", false},
		{"once with timeout", []string{"--once", "--timeout", "2ms", "--json"}, "2ms", true},
		{"old follow=false is once", []string{"--follow=false", "--timeout", "3ms", "--json"}, "3ms", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requests := 0
			key := feedbackCLIServer(t, func(w http.ResponseWriter, r *http.Request) {
				requests++
				if got := r.URL.Query().Get("timeout"); got != tc.wantTimeout {
					t.Errorf("request timeout = %q, want %q", got, tc.wantTimeout)
				}
				io.WriteString(w, `{"status":"pending","session_id":"012345abcdef","batches":[]}`)
			})
			var output bytes.Buffer
			if err := feedbackCommand(context.Background(), append([]string{"await", "--session", key}, tc.args...), &output); err != nil {
				t.Fatal(err)
			}
			if requests != 1 {
				t.Fatalf("requests = %d, want one bounded wait", requests)
			}
			assertPendingGuidance(t, output.String(), next, tc.wantJSON)
		})
	}
}

// A following wait never ends silently: when its total budget runs out, or
// it is stopped (Ctrl+C, or a host ending the command at its time limit), it
// prints pending with the one command to run next.
func TestFeedbackCLIFollowEndsWithPendingGuidance(t *testing.T) {
	const next = "HUNKYARD_OWNER_ID=claude:synthetic hunkyard feedback await --session 012345abcdef --json"
	for _, tc := range []struct {
		name     string
		args     []string
		cancel   bool
		wantJSON bool
	}{
		{"budget json", []string{"--max-wait", "30ms", "--json"}, false, true},
		{"budget text", []string{"--max-wait", "30ms"}, false, false},
		{"budget with follow", []string{"--follow", "--max-wait", "30ms", "--json"}, false, true},
		{"stopped json", []string{"--json"}, true, true},
		{"stopped text", nil, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			requests := 0
			key := feedbackCLIServer(t, func(w http.ResponseWriter, r *http.Request) {
				requests++
				if tc.cancel {
					cancel()
				}
				<-r.Context().Done()
			})
			var output bytes.Buffer
			err := feedbackCommand(ctx, append([]string{"await", "--session", key, "--timeout", "1ms"}, tc.args...), &output)
			if err != nil {
				t.Fatalf("error = %v, want pending output", err)
			}
			if !tc.cancel && ctx.Err() != nil {
				t.Fatal("the budget did not end the wait")
			}
			assertPendingGuidance(t, output.String(), next, tc.wantJSON)
		})
	}
}

func assertPendingGuidance(t *testing.T, output, next string, wantJSON bool) {
	t.Helper()
	if !wantJSON {
		if !strings.Contains(output, "Review pending") || !strings.Contains(output, "background") || !strings.Contains(output, next+"\n") {
			t.Fatalf("text output = %q", output)
		}
		return
	}
	var result struct {
		Status      string            `json:"status"`
		SessionID   string            `json:"session_id"`
		Batches     []json.RawMessage `json:"batches"`
		NextCommand string            `json:"next_command"`
		Instruction string            `json:"instruction"`
	}
	if err := json.Unmarshal([]byte(output), &result); err != nil {
		t.Fatalf("output %q: %v", output, err)
	}
	if result.Status != "pending" || result.SessionID != "012345abcdef" || result.Batches == nil || len(result.Batches) != 0 || result.NextCommand != next || result.Instruction != feedback.PendingInstruction {
		t.Fatalf("pending result = %+v", result)
	}
}

func TestFeedbackCLIFlagErrors(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{nil, "usage: hunkyard feedback <await|learn|ack> --session ID [--once]"},
		{[]string{"learn", "--session", "012345abcdef", "--follow"}, "--follow is only supported for await"},
		{[]string{"ack", "--session", "012345abcdef", "--follow"}, "--follow is only supported for await"},
		{[]string{"ack", "--session", "012345abcdef", "--once"}, "--once is only supported for await"},
		{[]string{"await", "--session", "012345abcdef", "--once", "--follow"}, "--once and --follow cannot be combined"},
		{[]string{"await", "--session", "012345abcdef", "--once", "--max-wait", "1m"}, "--max-wait is only supported for a following await"},
		{[]string{"ack", "--session", "012345abcdef", "--max-wait", "1m"}, "--max-wait is only supported for a following await"},
		{[]string{"await", "--session", "012345abcdef", "--max-wait", "-1s"}, "--max-wait must not be negative"},
		{[]string{"await", "--session", "012345abcdef", "--timeout", "46s"}, "at most 45s"},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			err := feedbackCommand(context.Background(), tc.args, io.Discard)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
		})
	}
}

// A review that is neither running nor paused stopped for good: a following
// await reports it instead of waiting.
func TestFeedbackCLIAwaitStoppedReview(t *testing.T) {
	home := t.TempDir()
	testutil.SetHome(t, home)
	for _, args := range [][]string{{"--json"}, {"--follow", "--json"}, {"--once", "--json"}} {
		var output bytes.Buffer
		err := feedbackCommand(context.Background(), append([]string{"await", "--session", "012345abcdef"}, args...), &output)
		if err == nil || !strings.Contains(err.Error(), "is not running") || output.Len() != 0 {
			t.Fatalf("%v: error = %v output = %q, want a stopped review reported", args, err, output.String())
		}
	}
}

func TestFeedbackHelpDescribesTheDefaultWait(t *testing.T) {
	var help string
	for _, command := range commandRegistry {
		if command.name == "feedback" {
			help = command.help
		}
	}
	for _, want := range []string{"[--once]", "[--max-wait 9m]", "background task", "do not poll", "next_command", "--follow is still accepted"} {
		if !strings.Contains(help, want) {
			t.Errorf("feedback help lacks %q:\n%s", want, help)
		}
	}
}

func TestFeedbackCLIAwaitDuringInitialization(t *testing.T) {
	previous := readyPollInterval
	readyPollInterval = time.Millisecond
	t.Cleanup(func() { readyPollInterval = previous })

	const loading = `{"status":"loading","message":"Initializing..."}`
	const published = `{"status":"published","batches":[]}`
	const initError = `{"status":"error","message":"could not initialize review"}`
	for _, tc := range []struct {
		name       string
		flags      []string
		firstBody  string
		nextStatus int
		nextBody   string
		requests   int
		wantBody   string
		wantError  string
	}{
		{"fresh daemon", nil, loading, http.StatusOK, published, 3, published, ""},
		{"init failed", nil, loading, http.StatusInternalServerError, initError, 3, initError, "HTTP 500"},
		{"other 503", nil, `{"status":"unavailable"}`, http.StatusOK, published, 1, `{"status":"unavailable"}`, "HTTP 503"},
		{"once", []string{"--once"}, loading, http.StatusOK, published, 1, loading, "HTTP 503"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requests := 0
			key := feedbackCLIServer(t, func(w http.ResponseWriter, r *http.Request) {
				requests++
				w.Header().Set("Content-Type", "application/json")
				if requests <= 2 {
					w.Header().Set("Retry-After", "1")
					w.WriteHeader(http.StatusServiceUnavailable)
					io.WriteString(w, tc.firstBody)
					return
				}
				w.WriteHeader(tc.nextStatus)
				io.WriteString(w, tc.nextBody)
			})
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			var output bytes.Buffer
			err := feedbackCommand(ctx, append([]string{"await", "--session", key, "--json"}, tc.flags...), &output)
			if tc.wantError == "" && err != nil || tc.wantError != "" && (err == nil || !strings.Contains(err.Error(), tc.wantError)) {
				t.Fatalf("error = %v, want %q", err, tc.wantError)
			}
			if got := strings.TrimSpace(output.String()); got != tc.wantBody {
				t.Fatalf("output = %q, want %q", got, tc.wantBody)
			}
			if requests != tc.requests {
				t.Fatalf("requests = %d, want %d", requests, tc.requests)
			}
		})
	}
}

func TestFeedbackCLIAwaitInitializationHonorsMaxWait(t *testing.T) {
	key := feedbackCLIServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Retry-After", "1")
		w.WriteHeader(http.StatusServiceUnavailable)
		io.WriteString(w, `{"status":"loading"}`)
	})
	var output bytes.Buffer
	err := feedbackCommand(context.Background(), []string{"await", "--session", key, "--json", "--max-wait", "100ms"}, &output)
	if err != nil {
		t.Fatalf("error = %v, want pending output", err)
	}
	assertPendingGuidance(t, output.String(), "HUNKYARD_OWNER_ID=claude:synthetic hunkyard feedback await --session "+key+" --json", true)
}

func TestFeedbackCLIFollowStopsOnError(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
	}{
		{"server error", http.StatusServiceUnavailable, "review unavailable"},
		{"authentication error", http.StatusForbidden, "wrong owner"},
		{"malformed JSON", http.StatusOK, "{"},
		{"missing status", http.StatusOK, "{}"},
		{"unknown status", http.StatusOK, `{"status":"accepted"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requests := 0
			key := feedbackCLIServer(t, func(w http.ResponseWriter, r *http.Request) {
				requests++
				if requests == 1 {
					io.WriteString(w, `{"status":"pending","batches":[]}`)
					return
				}
				w.WriteHeader(tc.status)
				io.WriteString(w, tc.body)
			})
			var output bytes.Buffer
			err := feedbackCommand(context.Background(), []string{"await", "--session", key, "--timeout", "1ms", "--follow", "--json"}, &output)
			if err == nil {
				t.Fatal("follow accepted a failed or invalid response")
			}
			if requests != 2 {
				t.Fatalf("follow made %d requests, want one pending wait then the error", requests)
			}
			if strings.Contains(output.String(), `"status":"pending"`) {
				t.Fatalf("follow printed pending output: %s", output.String())
			}
		})
	}
}

func TestFeedbackCLIFollowStopsOnTransportError(t *testing.T) {
	key := feedbackCLIServer(t, func(w http.ResponseWriter, r *http.Request) {
		panic(http.ErrAbortHandler)
	})
	var output bytes.Buffer
	err := feedbackCommand(context.Background(), []string{"await", "--session", key, "--timeout", "1ms", "--follow", "--json"}, &output)
	if err == nil {
		t.Fatal("follow ignored a transport error")
	}
	if output.Len() != 0 {
		t.Fatalf("failed follow printed output: %s", output.String())
	}
}

func feedbackCLIServer(t *testing.T, handler http.HandlerFunc) string {
	t.Helper()
	home := t.TempDir()
	testutil.SetHome(t, home)
	t.Setenv("HUNKYARD_OWNER_ID", "claude:synthetic")
	key := "012345abcdef"
	owner, err := feedback.OpenOwner(filepath.Join(home, ".hunkyard"), key, feedback.CurrentIdentity())
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/owner/challenge" {
			var request struct {
				Nonce string `json:"nonce"`
			}
			json.NewDecoder(r.Body).Decode(&request)
			proof, _ := owner.Proof(request.Nonce, key, "generation")
			json.NewEncoder(w).Encode(map[string]string{"proof": proof})
			return
		}
		if owner.Verify(r.Header.Get(feedback.OwnerHeader)) != nil {
			t.Error("CLI did not authenticate")
		}
		if r.URL.Path != "/api/feedback/await" || r.URL.Query().Get("timeout") == "" {
			t.Error("wrong feedback command")
		}
		handler(w, r)
	}))
	t.Cleanup(server.Close)
	u, _ := url.Parse(server.URL)
	port, _ := strconv.Atoi(u.Port())
	if err := daemon.WriteSessionFile(key, daemon.SessionEntry{Host: u.Hostname(), Port: port, StartedAt: "generation"}); err != nil {
		t.Fatal(err)
	}
	return key
}

// queueApproval publishes an approval into the review's feedback queue on
// disk, acknowledged or not, as a daemon that closed after it leaves it.
func queueApproval(t *testing.T, key string, ack bool) {
	t.Helper()
	dir, err := daemon.ReviewDir(key)
	if err != nil {
		t.Fatal(err)
	}
	store, err := feedback.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	batch, err := store.Publish("approval", feedback.Batch{Version: 1, ReviewID: key, SnapshotID: "snapshot_" + strings.Repeat("a", 64), Round: 1, Disposition: "approve", Comments: []feedback.Comment{}})
	if err != nil {
		t.Fatal(err)
	}
	if ack {
		if err := store.Ack(batch.ID); err != nil {
			t.Fatal(err)
		}
	}
}

// A review whose daemon closed after an approval is reported as closed, not
// as a review that is not running: approved with nothing left to do, or with
// the approval still queued and the command that delivers it.
func TestFeedbackCLIAwaitOnAClosedReview(t *testing.T) {
	const key = "012345abcdef"
	for _, tc := range []struct {
		name    string
		args    []string
		acked   bool
		want    string
		wantErr string
	}{
		{"handled approval", []string{"await", "--json"}, true, `{"approved":true,"pending":0,"review_id":"012345abcdef","status":"closed"}` + "\n", ""},
		{"handled approval, follow", []string{"await", "--follow", "--json"}, true, `{"approved":true,"pending":0,"review_id":"012345abcdef","status":"closed"}` + "\n", ""},
		{"handled approval, once", []string{"await", "--once", "--json"}, true, `{"approved":true,"pending":0,"review_id":"012345abcdef","status":"closed"}` + "\n", ""},
		{"handled approval, text", []string{"await"}, true, "Review 012345abcdef was approved and has closed. Nothing is waiting.\n", ""},
		{"queued approval", []string{"await", "--json"}, false, `{"approved":true,"command":"hunkyard --session 012345abcdef","pending":1,"review_id":"012345abcdef","status":"closed"}` + "\n", ""},
		{"ack needs the daemon", []string{"ack", "--batch", "batch_x", "--json"}, false, "", "reopen it with: hunkyard --session 012345abcdef"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testutil.SetHome(t, t.TempDir())
			t.Setenv("HUNKYARD_OWNER_ID", "claude:synthetic")
			queueApproval(t, key, tc.acked)
			args := append([]string{tc.args[0], "--session", key}, tc.args[1:]...)
			var output bytes.Buffer
			err := feedbackCommand(context.Background(), args, &output)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("error = %v, want %q", err, tc.wantErr)
				}
				return
			}
			if err != nil || output.String() != tc.want {
				t.Fatalf("output = %q, err = %v; want %q", output.String(), err, tc.want)
			}
		})
	}
}

// The daemon may close right after the approval is handled while a waiter
// is attached: every await mode reports the closed, approved review instead
// of a connection error.
func TestFeedbackCLIAwaitWhenTheDaemonClosesAfterApproval(t *testing.T) {
	for _, mode := range [][]string{nil, {"--follow"}, {"--once"}} {
		t.Run(strings.Join(append([]string{"default"}, mode...), " "), func(t *testing.T) {
			var key string
			key = feedbackCLIServer(t, func(w http.ResponseWriter, r *http.Request) {
				queueApproval(t, key, true)
				daemon.RemoveSessionFile(key)
				panic(http.ErrAbortHandler)
			})
			var output bytes.Buffer
			args := append([]string{"await", "--session", key, "--timeout", "1ms", "--json"}, mode...)
			if err := feedbackCommand(context.Background(), args, &output); err != nil {
				t.Fatalf("error = %v, want the closed review reported", err)
			}
			if !strings.Contains(output.String(), `"status":"closed"`) || !strings.Contains(output.String(), `"approved":true`) {
				t.Fatalf("output = %q", output.String())
			}
		})
	}
}

func TestFeedbackCLIAwaitReportsAHandledApproval(t *testing.T) {
	for _, follow := range []bool{false, true} {
		t.Run(fmt.Sprintf("follow=%v", follow), func(t *testing.T) {
			key := feedbackCLIServer(t, func(w http.ResponseWriter, r *http.Request) {
				io.WriteString(w, `{"status":"approved","batches":[]}`)
			})
			args := []string{"await", "--session", key, "--json"}
			if !follow {
				args = append(args, "--once")
			}
			var output bytes.Buffer
			if err := feedbackCommand(context.Background(), args, &output); err != nil {
				t.Fatal(err)
			}
			if want := `{"approved":true,"pending":0,"review_id":"` + key + `","status":"closed"}` + "\n"; output.String() != want {
				t.Fatalf("output = %q, want %q", output.String(), want)
			}
		})
	}
}
