package server

import (
	"bufio"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/BSH2409/hunkyard/internal/feedback"
	"github.com/BSH2409/hunkyard/internal/session"
	"github.com/BSH2409/hunkyard/internal/telemetry"
)

// telemetryOn isolates the telemetry folder and returns a reader of its events.
func telemetryOn(t *testing.T) func() []map[string]any {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "telemetry")
	t.Setenv("HUNKYARD_TELEMETRY_DIR", dir)
	t.Setenv("HUNKYARD_TELEMETRY", "1")
	t.Setenv("CLAUDE_SESSION_ID", "host-session-1")
	telemetry.ResetForTest()
	t.Cleanup(telemetry.ResetForTest)
	return func() []map[string]any {
		var events []map[string]any
		files, _ := filepath.Glob(filepath.Join(dir, "events-*.jsonl"))
		for _, name := range files {
			f, err := os.Open(name)
			if err != nil {
				t.Fatal(err)
			}
			scanner := bufio.NewScanner(f)
			for scanner.Scan() {
				var ev map[string]any
				if err := json.Unmarshal(scanner.Bytes(), &ev); err != nil {
					t.Fatal(err)
				}
				events = append(events, ev)
			}
			f.Close()
		}
		return events
	}
}

func eventsWhere(events []map[string]any, kind, action string) []map[string]any {
	var out []map[string]any
	for _, ev := range events {
		if ev["kind"] == kind && ev["action"] == action {
			out = append(out, ev)
		}
	}
	return out
}

func oneEvent(t *testing.T, read func() []map[string]any, kind, action string) map[string]any {
	t.Helper()
	got := eventsWhere(read(), kind, action)
	if len(got) != 1 {
		t.Fatalf("want one %s %s event, got %d in %v", kind, action, len(got), read())
	}
	ev := got[0]
	if ev["session"] != telemetry.HashSession("host-session-1") {
		t.Errorf("%s %s session = %v, want the hashed host session", kind, action, ev["session"])
	}
	return ev
}

func TestReviewStartAndResumeEvents(t *testing.T) {
	read := telemetryOn(t)
	s, sess := newTestServer(t)
	s.reviewPath = t.TempDir()
	s.SetSession(sess)
	ev := oneEvent(t, read, "review", "start")
	if ev["mode"] != "files" || ev["round"] != float64(1) || ev["files"] != float64(1) || ev["comments"] != float64(0) {
		t.Fatalf("start = %v", ev)
	}
	if _, has := ev["duration_ms"]; has {
		t.Fatalf("start carries a duration: %v", ev)
	}

	if err := session.WritePausedMarker(s.reviewPath, session.PausedMarker{PausedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	s.SetSession(sess)
	oneEvent(t, read, "review", "resume")
}

func TestReviewModeUsesTheReviewType(t *testing.T) {
	read := telemetryOn(t)
	s, sess := newTestServer(t)
	sess.ReviewType = "live"
	s.SetSession(sess)
	if ev := oneEvent(t, read, "review", "start"); ev["mode"] != "live" {
		t.Fatalf("mode = %v, want live", ev["mode"])
	}
}

func TestRoundCompleteEvent(t *testing.T) {
	read := telemetryOn(t)
	s, sess := newTestServer(t)
	sess.AddReviewComment("first", "tester")
	sess.AddReviewComment("second", "tester")
	if rec := serve(s, http.MethodPost, "/api/round-complete", "", nil); rec.Code != http.StatusOK {
		t.Fatalf("round-complete = %d %s", rec.Code, rec.Body)
	}
	ev := oneEvent(t, read, "review", "round_ready")
	if ev["round"] != float64(1) || ev["mode"] != "files" || ev["comments"] != float64(2) {
		t.Fatalf("round_ready = %v", ev)
	}
}

func TestFinishEvents(t *testing.T) {
	for _, tc := range []struct {
		name        string
		disposition string
		want        string
	}{
		{"approve", "approve", "approve"},
		{"changes", "request_changes", "finish"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			read := telemetryOn(t)
			s, _, _, _ := approvalServer(t)
			s.sessionStartedAt = time.Now().Add(-3 * time.Second)
			publishAs(t, s, "first", tc.disposition)
			ev := oneEvent(t, read, "review", tc.want)
			if d, _ := ev["duration_ms"].(float64); d < 3000 {
				t.Fatalf("duration_ms = %v, want at least 3000 since start", ev["duration_ms"])
			}
		})
	}
}

func TestLegacyFinishEvent(t *testing.T) {
	read := telemetryOn(t)
	s, _ := newTestServer(t)
	s.sessionStartedAt = time.Now().Add(-time.Second)
	if rec := serve(s, http.MethodPost, "/api/finish", "", nil); rec.Code != http.StatusOK {
		t.Fatalf("finish = %d %s", rec.Code, rec.Body)
	}
	oneEvent(t, read, "review", "approve")
}

func TestCloseAndPauseEvents(t *testing.T) {
	read := telemetryOn(t)
	s, _, owner, _ := approvalServer(t)
	s.sessionStartedAt = time.Now().Add(-2 * time.Second)
	publishAs(t, s, "first", "approve")
	ackAll(t, s, owner)
	if !s.closeIfApprovalHandled(5*time.Second, 2*time.Minute, time.Now().Add(6*time.Second)) {
		t.Fatal("approved review did not close")
	}
	ev := oneEvent(t, read, "review", "close")
	if d, _ := ev["duration_ms"].(float64); d < 2000 {
		t.Fatalf("close duration_ms = %v", ev["duration_ms"])
	}

	p, _, _, _ := pausableServer(t)
	if !p.pauseIfIdle(30*time.Minute, time.Now().Add(31*time.Minute)) {
		t.Fatal("idle review did not pause")
	}
	pause := eventsWhere(read(), "review", "pause")
	if len(pause) != 1 {
		t.Fatalf("want one pause event, got %v", read())
	}
	if _, has := pause[0]["duration_ms"]; has {
		t.Fatalf("pause carries a duration: %v", pause[0])
	}
}

func TestFeedbackEvents(t *testing.T) {
	read := telemetryOn(t)
	s, _, owner := askServer(t)
	t.Setenv("HUNKYARD_PREFERENCES_HOME", t.TempDir())
	hdr := map[string]string{feedback.OwnerHeader: owner.Credential()}

	// An await that times out records nothing.
	if rec := serve(s, http.MethodGet, "/api/feedback/await?timeout=10ms", "", hdr); rec.Code != http.StatusOK {
		t.Fatalf("await = %d %s", rec.Code, rec.Body)
	}
	if got := eventsWhere(read(), "feedback", "await"); len(got) != 0 {
		t.Fatalf("a timed-out await recorded %v", got)
	}

	ask(t, s, owner, `{"question":"Which secret question?","options":["Alpha","Beta","Gamma"]}`)
	ev := oneEvent(t, read, "feedback", "ask")
	if ev["items"] != float64(3) {
		t.Fatalf("ask = %v", ev)
	}

	store, err := s.feedbackStore()
	if err != nil {
		t.Fatal(err)
	}
	batch, err := store.Publish("test", feedback.Batch{Version: 1, ReviewID: "abcd1234ef01", SnapshotID: "snapshot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Round: 1, Disposition: "comment", Comments: []feedback.Comment{{ID: "human", Body: "Private comment body"}}})
	if err != nil {
		t.Fatal(err)
	}
	if rec := serve(s, http.MethodGet, "/api/feedback/await?timeout=1s", "", hdr); rec.Code != http.StatusOK {
		t.Fatalf("await = %d %s", rec.Code, rec.Body)
	}
	if ev := oneEvent(t, read, "feedback", "await"); ev["items"] != float64(1) {
		t.Fatalf("await = %v", ev)
	} else if _, has := ev["duration_ms"]; !has {
		t.Fatalf("await has no duration: %v", ev)
	}

	learn := `{"batch_id":"` + batch.ID + `","decisions":[{"comment_id":"human","revision":1,"kind":"ignore"}]}`
	if rec := serve(s, http.MethodPost, "/api/feedback/learn", learn, hdr); rec.Code != http.StatusOK {
		t.Fatalf("learn = %d %s", rec.Code, rec.Body)
	}
	if ev := oneEvent(t, read, "feedback", "learn"); ev["items"] != float64(1) {
		t.Fatalf("learn = %v", ev)
	}

	if rec := serve(s, http.MethodPost, "/api/feedback/ack", `{"batch_id":"nope"}`, hdr); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad ack = %d", rec.Code)
	}
	if got := eventsWhere(read(), "feedback", "ack"); len(got) != 0 {
		t.Fatalf("a failed ack recorded %v", got)
	}
	if rec := serve(s, http.MethodPost, "/api/feedback/ack", `{"batch_id":"`+batch.ID+`"}`, hdr); rec.Code != http.StatusOK {
		t.Fatalf("ack = %d %s", rec.Code, rec.Body)
	}
	if ev := oneEvent(t, read, "feedback", "ack"); ev["items"] != float64(1) {
		t.Fatalf("ack = %v", ev)
	}

	for _, ev := range read() {
		raw, _ := json.Marshal(ev)
		for _, secret := range []string{"secret question", "Alpha", "Private comment", "test.md"} {
			if strings.Contains(string(raw), secret) {
				t.Fatalf("event leaks %q: %s", secret, raw)
			}
		}
	}
}

func TestReviewEventsOffByDefault(t *testing.T) {
	read := telemetryOn(t)
	t.Setenv("HUNKYARD_TELEMETRY", "0")
	telemetry.ResetForTest()
	s, sess := newTestServer(t)
	s.SetSession(sess)
	serve(s, http.MethodPost, "/api/round-complete", "", nil)
	if got := read(); len(got) != 0 {
		t.Fatalf("telemetry off recorded %v", got)
	}
}
