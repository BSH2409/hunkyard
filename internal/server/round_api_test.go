package server

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/BSH2409/hunkyard/internal/session"
)

func newRoundsTestServer(t *testing.T) (*Server, *Session) {
	t.Helper()
	s, sess := newTestServer(t)
	r1 := "line1\nline2\nline3\n"
	r2 := "line1\nlineTWO\nline3\nline4\n"
	sess.Files[0].Content = r2
	sess.RoundSnapshots = map[string]map[int]session.RoundSnapshot{
		"test.md": {
			1: {Content: r1, Status: "modified"},
			2: {Content: r2, Status: "modified"},
		},
	}
	sess.ReviewRound = 2
	return s, sess
}

func TestHandleFileDiff_Round_FilesMode(t *testing.T) {
	s, _ := newRoundsTestServer(t)
	req := httptest.NewRequest("GET", "/api/file/diff?path=test.md&round=2", nil)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)

	if w.Code != 200 {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var resp map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if _, ok := resp["hunks"]; !ok {
		t.Fatalf("hunks missing: %v", resp)
	}
	if got, _ := resp["previous_content"].(string); got == "" {
		t.Fatalf("previous_content empty for R2: %v", resp)
	}
	hunks, _ := resp["hunks"].([]any)
	if len(hunks) == 0 {
		t.Fatalf("expected diff hunks for R1->R2, got none")
	}
}

func TestHandleFileDiff_Round_InvalidParam(t *testing.T) {
	s, _ := newRoundsTestServer(t)
	req := httptest.NewRequest("GET", "/api/file/diff?path=test.md&round=abc", nil)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	if w.Code != 400 {
		t.Fatalf("invalid round: status=%d", w.Code)
	}
}

func TestHandleFileDiff_Round_OutOfRange(t *testing.T) {
	s, _ := newRoundsTestServer(t)
	req := httptest.NewRequest("GET", "/api/file/diff?path=test.md&round=99", nil)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	if w.Code != 404 {
		t.Fatalf("out-of-range round: status=%d", w.Code)
	}
}

func TestHandleFileDiff_Round_R1NoPrevious(t *testing.T) {
	s, _ := newRoundsTestServer(t)
	req := httptest.NewRequest("GET", "/api/file/diff?path=test.md&round=1", nil)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var resp map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	hunks, _ := resp["hunks"].([]any)
	if len(hunks) != 0 {
		t.Fatalf("R1 baseline must have no diff hunks, got %v", hunks)
	}
}

func TestHandleSession_Round_FilesMode(t *testing.T) {
	s, sess := newRoundsTestServer(t)
	sess.Files = append(sess.Files, &FileEntry{
		Path:     "new.md",
		Status:   "added",
		FileType: "markdown",
		Content:  "n",
		Comments: []Comment{},
	})
	sess.RoundSnapshots["new.md"] = map[int]session.RoundSnapshot{
		2: {Content: "n", Status: "added"},
	}

	req := httptest.NewRequest("GET", "/api/session?round=1", nil)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("status=%d", w.Code)
	}
	var info SessionInfo
	if err := json.Unmarshal(w.Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}
	for _, f := range info.Files {
		if f.Path == "new.md" {
			t.Fatalf("new.md should be hidden at R1, files=%v", info.Files)
		}
	}
}

func TestHandleRounds_LineStats(t *testing.T) {
	s, _ := newRoundsTestServer(t)
	req := httptest.NewRequest("GET", "/api/rounds", nil)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("status=%d", w.Code)
	}
	var resp struct {
		CurrentRound int `json:"current_round"`
		Rounds       []struct {
			N         int `json:"n"`
			Additions int `json:"additions"`
			Deletions int `json:"deletions"`
		} `json:"rounds"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Rounds) != 2 {
		t.Fatalf("expected 2 rounds, got %d", len(resp.Rounds))
	}
	r1 := resp.Rounds[0]
	r2 := resp.Rounds[1]
	if r1.N != 1 || r1.Additions != 0 || r1.Deletions != 0 {
		t.Errorf("R1 must be baseline (zero stats): %+v", r1)
	}
	if r2.N != 2 {
		t.Errorf("expected R2 second, got %+v", r2)
	}
	if r2.Additions == 0 && r2.Deletions == 0 {
		t.Errorf("R2 must have non-zero line stats: %+v", r2)
	}
}

// Deliberately exposes the *current* Resolved / ResolvedRound values on every
// comment, not the state as of the requested round, so the frontend can compute
// round-faithful resolution from ResolvedRound itself.
func TestCommentsAtOrBeforeRound_ResolutionStateIsCurrent(t *testing.T) {
	srv, sess := newRoundsTestServer(t)
	sess.Lock()
	sess.ReviewRound = 1
	sess.Unlock()
	c, ok := sess.AddComment("test.md", 1, 1, "", "fix this", "alice", "")
	if !ok {
		t.Fatal("AddComment failed")
	}

	sess.Lock()
	sess.ReviewRound = 3
	sess.Unlock()
	if _, ok := sess.SetCommentResolved("test.md", c.ID, true); !ok {
		t.Fatal("SetCommentResolved failed")
	}

	req := httptest.NewRequest("GET", "/api/file/comments?path=test.md&round=1", nil)
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var got []Comment
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("expected 1 comment at round=1, got %d", len(got))
	}
	if !got[0].Resolved {
		t.Errorf("Resolved at round=1 = false; want true (Stage 1 exposes current state)")
	}
	if got[0].ResolvedRound != 3 {
		t.Errorf("ResolvedRound at round=1 = %d; want 3 (Stage 1 exposes the round of resolution)", got[0].ResolvedRound)
	}
}

func TestRoundParam_RejectInvalidConsistently(t *testing.T) {
	endpoints := []string{
		"/api/session",
		"/api/file?path=test.md",
		"/api/file/diff?path=test.md",
		"/api/file/comments?path=test.md",
		"/api/comments",
	}
	cases := []struct {
		name       string
		round      string
		omit       bool
		wantStatus int
	}{
		{name: "absent", omit: true, wantStatus: 200},
		{name: "empty", round: "", wantStatus: 200},
		{name: "garbage", round: "abc", wantStatus: 400},
		{name: "negative", round: "-1", wantStatus: 400},
		{name: "zero", round: "0", wantStatus: 400},
		{name: "very_large", round: "99999", wantStatus: 0},
	}
	for _, ep := range endpoints {
		ep := ep
		for _, tc := range cases {
			tc := tc
			t.Run(ep+"/"+tc.name, func(t *testing.T) {
				srv, _ := newRoundsTestServer(t)
				url := ep
				if !tc.omit {
					sep := "?"
					if strings.Contains(ep, "?") {
						sep = "&"
					}
					url = ep + sep + "round=" + tc.round
				}
				req := httptest.NewRequest("GET", url, nil)
				w := httptest.NewRecorder()
				srv.ServeHTTP(w, req)
				if tc.wantStatus == 400 {
					if w.Code != 400 {
						t.Errorf("%s round=%q: status=%d, want 400 (body=%s)", ep, tc.round, w.Code, w.Body.String())
					}
					return
				}
				if tc.wantStatus == 200 && w.Code != 200 {
					t.Errorf("%s round=%q: status=%d, want 200 (body=%s)", ep, tc.round, w.Code, w.Body.String())
				}
				if tc.wantStatus == 0 && w.Code == 400 {
					t.Errorf("%s round=%q: unexpectedly returned 400 (body=%s)", ep, tc.round, w.Body.String())
				}
			})
		}
	}
}

func TestHandleFileComments_RoundFiltersReplies(t *testing.T) {
	s, sess := newRoundsTestServer(t)
	sess.Files[0].Comments = []Comment{
		{
			ID: "c1", ReviewRound: 1, Body: "parent",
			Replies: []Reply{
				{ID: "rp1", ReviewRound: 1, Body: "early"},
				{ID: "rp2", ReviewRound: 2, Body: "late"},
			},
		},
	}

	req := httptest.NewRequest("GET", "/api/file/comments?path=test.md&round=1", nil)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("round=1 status=%d body=%s", w.Code, w.Body.String())
	}
	var r1 []Comment
	if err := json.Unmarshal(w.Body.Bytes(), &r1); err != nil {
		t.Fatal(err)
	}
	if len(r1) != 1 || len(r1[0].Replies) != 1 || r1[0].Replies[0].ID != "rp1" {
		t.Fatalf("round=1 expected single reply rp1, got %+v", r1)
	}

	req = httptest.NewRequest("GET", "/api/file/comments?path=test.md&round=2", nil)
	w = httptest.NewRecorder()
	s.ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("round=2 status=%d body=%s", w.Code, w.Body.String())
	}
	var r2 []Comment
	if err := json.Unmarshal(w.Body.Bytes(), &r2); err != nil {
		t.Fatal(err)
	}
	if len(r2) != 1 || len(r2[0].Replies) != 2 {
		t.Fatalf("round=2 expected both replies, got %+v", r2)
	}
}

func TestHandleRounds_GitMode(t *testing.T) {
	s, sess := newTestServer(t)
	sess.Mode = "git"
	req := httptest.NewRequest("GET", "/api/rounds", nil)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("status=%d", w.Code)
	}
	var resp struct {
		Rounds []any `json:"rounds"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Rounds) != 0 {
		t.Errorf("git mode must return empty rounds, got %d", len(resp.Rounds))
	}
}

func TestLineStatsForRound_FileAddedAtRoundN(t *testing.T) {
	sess := &Session{
		Mode: "files",
		RoundSnapshots: map[string]map[int]session.RoundSnapshot{
			"new.md": {
				2: {Content: "a\nb\nc"},
			},
		},
	}
	if adds, dels := lineStatsForRound(sess, 2); adds != 3 || dels != 0 {
		t.Errorf("file added at R2 = +%d -%d, want +3 -0", adds, dels)
	}
}

func TestLineStatsForRound_R1IsBaseline(t *testing.T) {
	sess := &Session{
		Mode: "files",
		RoundSnapshots: map[string]map[int]session.RoundSnapshot{
			"a.md": {1: {Content: "anything\n"}},
		},
	}
	adds, dels := lineStatsForRound(sess, 1)
	if adds != 0 || dels != 0 {
		t.Errorf("R1 stats must be 0/0, got %d/%d", adds, dels)
	}
}
