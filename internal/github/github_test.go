package github

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/BSH2409/hunkyard/internal/review"
	"github.com/BSH2409/hunkyard/internal/session"
)

func init() {
	SetFetchGHUserNameForTest(func(string) (string, error) { return "", nil })
}

func TestSetFetchGHUserNameForTestRestores(t *testing.T) {
	restore := SetFetchGHUserNameForTest(func(login string) (string, error) { return "Name of " + login, nil })
	if got, _ := fetchGHUserName("ada"); got != "Name of ada" {
		t.Fatalf("swapped lookup = %q, want %q", got, "Name of ada")
	}
	restore()
	if got, _ := fetchGHUserName("ada"); got != "" {
		t.Fatalf("restored lookup = %q, want the init stub's empty name", got)
	}
}

func TestMergeGHComments_BasicConversion(t *testing.T) {
	comments := []ghComment{
		{
			ID:   1,
			Path: "main.go",
			Line: 10,
			Side: "RIGHT",
			Body: "Fix this bug",
			User: struct {
				Login string `json:"login"`
			}{Login: "reviewer1"},
			CreatedAt: "2025-01-01T00:00:00Z",
		},
		{
			ID:        2,
			Path:      "main.go",
			Line:      25,
			StartLine: 20,
			Side:      "RIGHT",
			Body:      "This whole block needs refactoring",
			User: struct {
				Login string `json:"login"`
			}{Login: "reviewer2"},
			CreatedAt: "2025-01-01T00:00:00Z",
		},
	}

	cj := HunkyardJSON{Branch: "feature-branch", BaseRef: "abc123", ReviewRound: 1, Files: make(map[string]HunkyardJSONFile)}
	mergeGHComments(&cj, comments)

	if cj.Branch != "feature-branch" {
		t.Errorf("Branch = %q, want %q", cj.Branch, "feature-branch")
	}
	if cj.BaseRef != "abc123" {
		t.Errorf("BaseRef = %q, want %q", cj.BaseRef, "abc123")
	}

	cf, ok := cj.Files["main.go"]
	if !ok {
		t.Fatal("expected main.go in files")
	}
	if len(cf.Comments) != 2 {
		t.Fatalf("expected 2 comments, got %d", len(cf.Comments))
	}

	c1 := cf.Comments[0]
	if c1.StartLine != 10 || c1.EndLine != 10 {
		t.Errorf("c1 lines = %d-%d, want 10-10", c1.StartLine, c1.EndLine)
	}
	if c1.Body != "Fix this bug" {
		t.Errorf("c1 body = %q, want %q", c1.Body, "Fix this bug")
	}
	if c1.Author != "reviewer1" {
		t.Errorf("c1 author = %q, want %q", c1.Author, "reviewer1")
	}

	c2 := cf.Comments[1]
	if c2.StartLine != 20 || c2.EndLine != 25 {
		t.Errorf("c2 lines = %d-%d, want 20-25", c2.StartLine, c2.EndLine)
	}
	if c2.Author != "reviewer2" {
		t.Errorf("c2 author = %q, want %q", c2.Author, "reviewer2")
	}
}

func TestGHVersionSupportsSlurp(t *testing.T) {
	tests := []struct {
		name    string
		version string
		want    bool
	}{
		{name: "older than 2.48.0", version: "gh version 2.47.0 (2025-01-01)\n", want: false},
		{name: "exactly 2.48.0", version: "gh version 2.48.0 (2025-01-01)\n", want: true},
		{name: "newer patch release", version: "gh version 2.48.1 (2025-01-01)\n", want: true},
		{name: "newer minor release", version: "gh version 2.49.0 (2025-01-01)\n", want: true},
		{name: "prefixed version", version: "gh version v2.48.0 (2025-01-01)\n", want: true},
		{name: "prerelease", version: "gh version 2.48.0-rc1 (2025-01-01)\n", want: true},
		{name: "invalid output", version: "not a gh version", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ghVersionSupportsSlurp(tt.version); got != tt.want {
				t.Fatalf("ghVersionSupportsSlurp(%q) = %v, want %v", tt.version, got, tt.want)
			}
		})
	}
}

func TestMergeGHComments_FiltersLeftSide(t *testing.T) {
	comments := []ghComment{
		{ID: 1, Path: "old.go", Line: 5, Side: "LEFT", Body: "old code comment"},
		{ID: 2, Path: "new.go", Line: 5, Side: "RIGHT", Body: "new code comment"},
	}

	cj := HunkyardJSON{Branch: "branch", BaseRef: "base", ReviewRound: 1, Files: make(map[string]HunkyardJSONFile)}
	mergeGHComments(&cj, comments)

	if _, ok := cj.Files["old.go"]; ok {
		t.Error("LEFT-side comment should be filtered out")
	}
	if _, ok := cj.Files["new.go"]; !ok {
		t.Error("RIGHT-side comment should be included")
	}
}

func TestMergeGHComments_SkipsNoLineComments(t *testing.T) {
	comments := []ghComment{
		{ID: 1, Path: "main.go", Line: 0, Side: "RIGHT", Body: "PR-level comment"},
	}

	cj := HunkyardJSON{Branch: "branch", BaseRef: "base", ReviewRound: 1, Files: make(map[string]HunkyardJSONFile)}
	mergeGHComments(&cj, comments)

	if len(cj.Files) != 0 {
		t.Error("comments with Line=0 should be skipped")
	}
}

func TestBuildReviewPayload_EmptyMessageByDefault(t *testing.T) {
	comments := []map[string]any{{"path": "main.go", "line": 1, "side": "RIGHT", "body": "fix"}}
	data, err := buildReviewPayload(comments, "", "COMMENT")
	if err != nil {
		t.Fatalf("buildReviewPayload: %v", err)
	}
	var payload map[string]any
	if err := json.Unmarshal(data, &payload); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if payload["body"] != "" {
		t.Errorf("body = %q, want empty string", payload["body"])
	}
	if payload["event"] != "COMMENT" {
		t.Errorf("event = %q, want COMMENT", payload["event"])
	}
}

func TestBuildReviewPayload_CustomMessage(t *testing.T) {
	comments := []map[string]any{{"path": "main.go", "line": 1, "side": "RIGHT", "body": "fix"}}
	data, err := buildReviewPayload(comments, "Round 2 review", "COMMENT")
	if err != nil {
		t.Fatalf("buildReviewPayload: %v", err)
	}
	var payload map[string]any
	if err := json.Unmarshal(data, &payload); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if payload["body"] != "Round 2 review" {
		t.Errorf("body = %q, want %q", payload["body"], "Round 2 review")
	}
}

func TestBuildReviewPayload_ApproveEvent(t *testing.T) {
	comments := []map[string]any{{"path": "main.go", "line": 1, "side": "RIGHT", "body": "lgtm"}}
	data, err := buildReviewPayload(comments, "", "APPROVE")
	if err != nil {
		t.Fatalf("buildReviewPayload: %v", err)
	}
	var payload map[string]any
	if err := json.Unmarshal(data, &payload); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if payload["event"] != "APPROVE" {
		t.Errorf("event = %q, want APPROVE", payload["event"])
	}
}

func TestBuildReviewPayload_RequestChangesEvent(t *testing.T) {
	comments := []map[string]any{{"path": "main.go", "line": 1, "side": "RIGHT", "body": "fix this"}}
	data, err := buildReviewPayload(comments, "Needs work", "REQUEST_CHANGES")
	if err != nil {
		t.Fatalf("buildReviewPayload: %v", err)
	}
	var payload map[string]any
	if err := json.Unmarshal(data, &payload); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if payload["event"] != "REQUEST_CHANGES" {
		t.Errorf("event = %q, want REQUEST_CHANGES", payload["event"])
	}
	if payload["body"] != "Needs work" {
		t.Errorf("body = %q, want %q", payload["body"], "Needs work")
	}
}

func TestHunkyardJSONToGHComments_BasicConversion(t *testing.T) {
	cj := HunkyardJSON{
		Files: map[string]HunkyardJSONFile{
			"auth.go": {
				Comments: []Comment{
					{ID: "c1", StartLine: 10, EndLine: 10, Body: "single line"},
					{ID: "c2", StartLine: 20, EndLine: 25, Body: "multi line"},
					{ID: "c3", StartLine: 30, EndLine: 30, Body: "resolved", Resolved: true},
				},
			},
		},
	}

	comments := hunkyardJSONToGHComments(cj)

	if len(comments) != 2 {
		t.Fatalf("expected 2 comments (resolved filtered), got %d", len(comments))
	}

	c1 := comments[0]
	if c1["path"] != "auth.go" || c1["line"] != 10 || c1["side"] != "RIGHT" {
		t.Errorf("c1 = %v", c1)
	}
	if _, ok := c1["start_line"]; ok {
		t.Error("single-line comment should not have start_line")
	}

	c2 := comments[1]
	if c2["start_line"] != 20 || c2["line"] != 25 {
		t.Errorf("c2 = %v", c2)
	}
}

func TestMergeGHComments_PreservesExistingComments(t *testing.T) {
	cj := HunkyardJSON{
		Branch: "feature", BaseRef: "abc", ReviewRound: 1,
		Files: map[string]HunkyardJSONFile{
			"main.go": {
				Status: "modified",
				Comments: []Comment{
					{ID: "c1", StartLine: 5, EndLine: 5, Body: "existing local comment", CreatedAt: "2025-01-01T00:00:00Z"},
				},
			},
		},
	}

	ghComments := []ghComment{
		{ID: 100, Path: "main.go", Line: 20, Side: "RIGHT", Body: "new from GH",
			User: struct {
				Login string `json:"login"`
			}{Login: "reviewer"},
			CreatedAt: "2025-01-02T00:00:00Z"},
	}

	added := mergeGHComments(&cj, ghComments)
	if added != 1 {
		t.Errorf("added = %d, want 1", added)
	}

	cf := cj.Files["main.go"]
	if len(cf.Comments) != 2 {
		t.Fatalf("expected 2 comments (1 existing + 1 new), got %d", len(cf.Comments))
	}
	if cf.Comments[0].Body != "existing local comment" {
		t.Errorf("existing comment body = %q", cf.Comments[0].Body)
	}
	if cf.Comments[1].Body != "new from GH" {
		t.Errorf("new comment body = %q", cf.Comments[1].Body)
	}
	if cf.Comments[1].Author != "reviewer" {
		t.Errorf("new comment author = %q", cf.Comments[1].Author)
	}
	if !strings.HasPrefix(cf.Comments[1].ID, "c_") || len(cf.Comments[1].ID) != 8 {
		t.Errorf("new comment ID = %q, want c_ prefix + 6 hex chars", cf.Comments[1].ID)
	}
}

func TestHunkyardJSONToGHComments_SkipsResolved(t *testing.T) {
	cj := HunkyardJSON{
		Files: map[string]HunkyardJSONFile{
			"main.go": {
				Comments: []Comment{
					{ID: "c1", StartLine: 1, EndLine: 1, Body: "done", Resolved: true},
				},
			},
		},
	}

	comments := hunkyardJSONToGHComments(cj)
	if len(comments) != 0 {
		t.Errorf("expected 0 comments, got %d", len(comments))
	}
}

func TestHunkyardJSONToGHComments_BodyNotPrefixedWithAuthor(t *testing.T) {
	cj := HunkyardJSON{
		Files: map[string]HunkyardJSONFile{
			"main.go": {
				Comments: []Comment{
					{ID: "c1", StartLine: 10, EndLine: 10, Body: "fix this", Author: "reviewer1"},
				},
			},
		},
	}

	comments := hunkyardJSONToGHComments(cj)
	if len(comments) != 1 {
		t.Fatalf("expected 1 comment, got %d", len(comments))
	}
	if comments[0]["body"] != "fix this" {
		t.Errorf("body = %q, want %q (should not include author prefix)", comments[0]["body"], "fix this")
	}
}

func TestMergeGHComments_DeduplicatesOnRepeatedPull(t *testing.T) {
	comments := []ghComment{
		{ID: 1, Path: "main.go", Line: 10, Side: "RIGHT", Body: "Fix this",
			User: struct {
				Login string `json:"login"`
			}{Login: "alice"},
			CreatedAt: "2025-01-01T00:00:00Z"},
	}

	cj := HunkyardJSON{Branch: "b", BaseRef: "r", ReviewRound: 1, Files: make(map[string]HunkyardJSONFile)}

	added := mergeGHComments(&cj, comments)
	if added != 1 {
		t.Fatalf("first pull: added = %d, want 1", added)
	}

	added = mergeGHComments(&cj, comments)
	if added != 0 {
		t.Fatalf("second pull: added = %d, want 0 (duplicate)", added)
	}

	cf := cj.Files["main.go"]
	if len(cf.Comments) != 1 {
		t.Fatalf("expected 1 comment after dedup, got %d", len(cf.Comments))
	}
}

func TestMergeGHComments_Threading(t *testing.T) {
	cj := &HunkyardJSON{Files: map[string]HunkyardJSONFile{}}
	ghComments := []ghComment{
		{ID: 101, Path: "server.go", Line: 42, Side: "RIGHT",
			Body: "Too complex", User: struct {
				Login string `json:"login"`
			}{"reviewer"}, CreatedAt: "2025-01-01T00:00:00Z"},
		{ID: 102, Path: "server.go", Line: 42, Side: "RIGHT",
			Body: "Agreed, split it", User: struct {
				Login string `json:"login"`
			}{"author"}, CreatedAt: "2025-01-01T00:01:00Z",
			InReplyToID: 101},
		{ID: 103, Path: "server.go", Line: 42, Side: "RIGHT",
			Body: "Will do", User: struct {
				Login string `json:"login"`
			}{"reviewer"}, CreatedAt: "2025-01-01T00:02:00Z",
			InReplyToID: 101},
	}

	added := mergeGHComments(cj, ghComments)

	cf := cj.Files["server.go"]
	if len(cf.Comments) != 1 {
		t.Fatalf("expected 1 comment, got %d", len(cf.Comments))
	}
	if cf.Comments[0].GitHubID != 101 {
		t.Errorf("root GitHubID = %d, want 101", cf.Comments[0].GitHubID)
	}
	if len(cf.Comments[0].Replies) != 2 {
		t.Fatalf("expected 2 replies, got %d", len(cf.Comments[0].Replies))
	}
	if cf.Comments[0].Replies[0].GitHubID != 102 {
		t.Errorf("reply 1 GitHubID = %d, want 102", cf.Comments[0].Replies[0].GitHubID)
	}
	if cf.Comments[0].Replies[1].GitHubID != 103 {
		t.Errorf("reply 2 GitHubID = %d, want 103", cf.Comments[0].Replies[1].GitHubID)
	}
	if added != 3 {
		t.Errorf("added = %d, want 3", added)
	}
}

func TestMergeGHComments_ThreadDedup(t *testing.T) {
	cj := &HunkyardJSON{Files: map[string]HunkyardJSONFile{}}
	ghComments := []ghComment{
		{ID: 101, Path: "server.go", Line: 42, Side: "RIGHT",
			Body: "Fix this", User: struct {
				Login string `json:"login"`
			}{"reviewer"}, CreatedAt: "2025-01-01T00:00:00Z"},
		{ID: 102, Path: "server.go", Line: 42, Side: "RIGHT",
			Body: "Done", User: struct {
				Login string `json:"login"`
			}{"author"}, CreatedAt: "2025-01-01T00:01:00Z",
			InReplyToID: 101},
	}

	mergeGHComments(cj, ghComments)
	added := mergeGHComments(cj, ghComments)

	cf := cj.Files["server.go"]
	if len(cf.Comments) != 1 {
		t.Fatalf("expected 1 comment after dedup, got %d", len(cf.Comments))
	}
	if len(cf.Comments[0].Replies) != 1 {
		t.Fatalf("expected 1 reply after dedup, got %d", len(cf.Comments[0].Replies))
	}
	if added != 0 {
		t.Errorf("added on second pull = %d, want 0", added)
	}
}

func TestMergeGHComments_NewReplyOnExistingRoot(t *testing.T) {
	cj := &HunkyardJSON{Files: map[string]HunkyardJSONFile{}}
	ghComments1 := []ghComment{
		{ID: 101, Path: "server.go", Line: 42, Side: "RIGHT",
			Body: "Fix this", User: struct {
				Login string `json:"login"`
			}{"reviewer"}, CreatedAt: "2025-01-01T00:00:00Z"},
		{ID: 102, Path: "server.go", Line: 42, Side: "RIGHT",
			Body: "Done", User: struct {
				Login string `json:"login"`
			}{"author"}, CreatedAt: "2025-01-01T00:01:00Z",
			InReplyToID: 101},
	}
	mergeGHComments(cj, ghComments1)

	ghComments2 := []ghComment{
		{ID: 101, Path: "server.go", Line: 42, Side: "RIGHT",
			Body: "Fix this", User: struct {
				Login string `json:"login"`
			}{"reviewer"}, CreatedAt: "2025-01-01T00:00:00Z"},
		{ID: 102, Path: "server.go", Line: 42, Side: "RIGHT",
			Body: "Done", User: struct {
				Login string `json:"login"`
			}{"author"}, CreatedAt: "2025-01-01T00:01:00Z",
			InReplyToID: 101},
		{ID: 103, Path: "server.go", Line: 42, Side: "RIGHT",
			Body: "Thanks!", User: struct {
				Login string `json:"login"`
			}{"reviewer"}, CreatedAt: "2025-01-01T00:02:00Z",
			InReplyToID: 101},
	}
	added := mergeGHComments(cj, ghComments2)

	cf := cj.Files["server.go"]
	if len(cf.Comments) != 1 {
		t.Fatalf("expected 1 comment, got %d", len(cf.Comments))
	}
	if len(cf.Comments[0].Replies) != 2 {
		t.Fatalf("expected 2 replies, got %d", len(cf.Comments[0].Replies))
	}
	if added != 1 {
		t.Errorf("added = %d, want 1 (only the new reply)", added)
	}
}

func TestMergeGHComments_OrphanReply(t *testing.T) {
	cj := &HunkyardJSON{Files: map[string]HunkyardJSONFile{
		"server.go": {
			Status: "modified",
			Comments: []Comment{
				{ID: "c1", StartLine: 42, EndLine: 42, Body: "Fix this",
					Author: "reviewer", GitHubID: 101, CreatedAt: "2025-01-01T00:00:00Z"},
			},
		},
	}}

	ghComments := []ghComment{
		{ID: 102, Path: "server.go", Line: 42, Side: "RIGHT",
			Body: "Done", User: struct {
				Login string `json:"login"`
			}{"author"}, CreatedAt: "2025-01-01T00:01:00Z",
			InReplyToID: 101},
	}
	added := mergeGHComments(cj, ghComments)

	cf := cj.Files["server.go"]
	if len(cf.Comments) != 1 {
		t.Fatalf("expected 1 comment, got %d", len(cf.Comments))
	}
	if len(cf.Comments[0].Replies) != 1 {
		t.Fatalf("expected 1 reply, got %d", len(cf.Comments[0].Replies))
	}
	if cf.Comments[0].Replies[0].GitHubID != 102 {
		t.Errorf("reply GitHubID = %d, want 102", cf.Comments[0].Replies[0].GitHubID)
	}
	if added != 1 {
		t.Errorf("added = %d, want 1", added)
	}
}

func TestMergeGHComments_FlatCommentsStillWork(t *testing.T) {
	cj := &HunkyardJSON{Files: map[string]HunkyardJSONFile{}}
	ghComments := []ghComment{
		{ID: 201, Path: "main.go", Line: 10, Side: "RIGHT",
			Body: "Fix this bug", User: struct {
				Login string `json:"login"`
			}{"reviewer1"}, CreatedAt: "2025-01-01T00:00:00Z"},
		{ID: 202, Path: "main.go", Line: 25, StartLine: 20, Side: "RIGHT",
			Body: "Refactor this", User: struct {
				Login string `json:"login"`
			}{"reviewer2"}, CreatedAt: "2025-01-01T00:00:00Z"},
	}

	added := mergeGHComments(cj, ghComments)

	cf := cj.Files["main.go"]
	if len(cf.Comments) != 2 {
		t.Fatalf("expected 2 comments, got %d", len(cf.Comments))
	}
	if cf.Comments[0].GitHubID != 201 {
		t.Errorf("c1 GitHubID = %d, want 201", cf.Comments[0].GitHubID)
	}
	if cf.Comments[1].GitHubID != 202 {
		t.Errorf("c2 GitHubID = %d, want 202", cf.Comments[1].GitHubID)
	}
	if len(cf.Comments[0].Replies) != 0 {
		t.Errorf("c1 should have no replies, got %d", len(cf.Comments[0].Replies))
	}
	if added != 2 {
		t.Errorf("added = %d, want 2", added)
	}
}

func TestMergeGHComments_ReplySortedByCreatedAt(t *testing.T) {
	cj := &HunkyardJSON{Files: map[string]HunkyardJSONFile{}}
	ghComments := []ghComment{
		{ID: 301, Path: "util.go", Line: 5, Side: "RIGHT",
			Body: "Root", User: struct {
				Login string `json:"login"`
			}{"alice"}, CreatedAt: "2025-01-01T00:00:00Z"},
		{ID: 303, Path: "util.go", Line: 5, Side: "RIGHT",
			Body: "Third", User: struct {
				Login string `json:"login"`
			}{"alice"}, CreatedAt: "2025-01-01T00:03:00Z",
			InReplyToID: 301},
		{ID: 302, Path: "util.go", Line: 5, Side: "RIGHT",
			Body: "Second", User: struct {
				Login string `json:"login"`
			}{"bob"}, CreatedAt: "2025-01-01T00:01:00Z",
			InReplyToID: 301},
	}

	mergeGHComments(cj, ghComments)

	cf := cj.Files["util.go"]
	if len(cf.Comments[0].Replies) != 2 {
		t.Fatalf("expected 2 replies, got %d", len(cf.Comments[0].Replies))
	}
	if cf.Comments[0].Replies[0].Body != "Second" {
		t.Errorf("first reply body = %q, want 'Second'", cf.Comments[0].Replies[0].Body)
	}
	if cf.Comments[0].Replies[1].Body != "Third" {
		t.Errorf("second reply body = %q, want 'Third'", cf.Comments[0].Replies[1].Body)
	}
}

func TestHunkyardJSONToGHComments_WithReplies(t *testing.T) {
	cj := HunkyardJSON{
		Files: map[string]HunkyardJSONFile{
			"server.go": {
				Comments: []Comment{
					{ID: "c1", StartLine: 42, EndLine: 42, Body: "Fix this",
						Replies: []Reply{{ID: "c1-r1", Body: "Done", Author: "agent"}}},
				},
			},
		},
	}
	comments := hunkyardJSONToGHComments(cj)
	if len(comments) != 1 {
		t.Fatalf("expected 1 comment, got %d", len(comments))
	}
}

func TestCollectNewRepliesForPush(t *testing.T) {
	cf := HunkyardJSONFile{
		Comments: []Comment{
			{ID: "c1", GitHubID: 101, StartLine: 42, EndLine: 42, Body: "Fix this",
				Replies: []Reply{
					{ID: "c1-r1", GitHubID: 201, Body: "Already on GH"},
					{ID: "c1-r2", GitHubID: 0, Body: "New reply to push", Author: "agent"},
				}},
		},
	}

	replies := collectNewRepliesForPush(cf, nil)
	if len(replies) != 1 {
		t.Fatalf("expected 1 new reply, got %d", len(replies))
	}
	if replies[0].Body != "New reply to push" {
		t.Errorf("reply body = %q", replies[0].Body)
	}
	if replies[0].ParentGHID != 101 {
		t.Errorf("parent GHID = %d, want 101", replies[0].ParentGHID)
	}
}

func TestCollectNewRepliesForPush_NoGitHubRoot(t *testing.T) {
	cf := HunkyardJSONFile{
		Comments: []Comment{
			{ID: "c1", GitHubID: 0, StartLine: 42, EndLine: 42, Body: "Local comment",
				Replies: []Reply{
					{ID: "c1-r1", GitHubID: 0, Body: "Local reply"},
				}},
		},
	}

	replies := collectNewRepliesForPush(cf, nil)
	if len(replies) != 0 {
		t.Fatalf("expected 0 replies for local-only comment, got %d", len(replies))
	}
}

func TestCollectNewRepliesForPush_ParentSources(t *testing.T) {
	cases := []struct {
		name        string
		cf          HunkyardJSONFile
		wantReplies int
	}{
		{
			name: "parent imported via pull",
			cf: HunkyardJSONFile{
				Comments: []Comment{{
					ID: "c1", GitHubID: 555, StartLine: 1, EndLine: 1, Body: "imported",
					Replies: []Reply{{ID: "c1-r1", GitHubID: 0, Body: "ack"}},
				}},
			},
			wantReplies: 1,
		},
		{
			name: "parent pushed by us previously",
			cf: HunkyardJSONFile{
				Comments: []Comment{{
					ID: "c1", GitHubID: 777, StartLine: 1, EndLine: 1, Body: "ours",
					Replies: []Reply{{ID: "c1-r1", GitHubID: 0, Body: "follow-up"}},
				}},
			},
			wantReplies: 1,
		},
		{
			name: "reply already pushed — skipped",
			cf: HunkyardJSONFile{
				Comments: []Comment{{
					ID: "c1", GitHubID: 555, StartLine: 1, EndLine: 1, Body: "imported",
					Replies: []Reply{{ID: "c1-r1", GitHubID: 999, Body: "synced"}},
				}},
			},
			wantReplies: 0,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := collectNewRepliesForPush(tc.cf, nil)
			if len(got) != tc.wantReplies {
				t.Fatalf("got %d replies, want %d: %+v", len(got), tc.wantReplies, got)
			}
		})
	}
}

func TestFindReviewFileByCommentID_NotInAnyFile(t *testing.T) {
	home := t.TempDir()
	setHome(t, home)

	reviewDir := filepath.Join(home, ".hunkyard", "reviews")
	os.MkdirAll(reviewDir, 0755)

	cj := HunkyardJSON{Files: map[string]HunkyardJSONFile{
		"test.md": {Comments: []Comment{{ID: "c_abc", StartLine: 1, EndLine: 1, Body: "x"}}},
	}}
	data, _ := json.MarshalIndent(cj, "", "  ")
	os.WriteFile(filepath.Join(reviewDir, "review1.json"), data, 0644)

	_, err := findReviewFileByCommentID("c_nonexistent", "/excluded.json")
	if err == nil {
		t.Fatal("expected error for comment not in any file")
	}
	if !strings.Contains(err.Error(), "not found in any") {
		t.Errorf("error = %q", err.Error())
	}
}

func TestFindReviewFileByCommentID_InReviewComments(t *testing.T) {
	home := t.TempDir()
	setHome(t, home)

	reviewDir := filepath.Join(home, ".hunkyard", "reviews")
	os.MkdirAll(reviewDir, 0755)

	cj := HunkyardJSON{
		ReviewComments: []Comment{{ID: "r_review1", Body: "General feedback"}},
		Files:          map[string]HunkyardJSONFile{},
	}
	data, _ := json.MarshalIndent(cj, "", "  ")
	os.WriteFile(filepath.Join(reviewDir, "review1.json"), data, 0644)

	path, err := findReviewFileByCommentID("r_review1", "/excluded.json")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if filepath.Base(path) != "review1.json" {
		t.Errorf("expected review1.json, got %s", filepath.Base(path))
	}
}

func TestFindReviewFileByCommentID_FolderForm(t *testing.T) {
	home := t.TempDir()
	setHome(t, home)

	reviewDir := filepath.Join(home, ".hunkyard", "reviews")
	folder := filepath.Join(reviewDir, "key1")
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}

	cj := HunkyardJSON{
		ReviewComments: []Comment{{ID: "r_folder1", Body: "From folder"}},
		Files:          map[string]HunkyardJSONFile{},
	}
	data, _ := json.MarshalIndent(cj, "", "  ")
	if err := os.WriteFile(filepath.Join(folder, "review.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}

	got, err := findReviewFileByCommentID("r_folder1", "/excluded.json")
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	if got != folder {
		t.Errorf("got %q, want folder identity %q", got, folder)
	}
}

func TestHunkyardJSONToGHComments_SkipsAlreadyPushed(t *testing.T) {
	cj := HunkyardJSON{
		Files: map[string]HunkyardJSONFile{
			"main.go": {
				Comments: []Comment{
					{ID: "c1", EndLine: 5, Body: "new", GitHubID: 0},
					{ID: "c2", EndLine: 10, Body: "already pushed", GitHubID: 123},
				},
			},
		},
	}
	comments := hunkyardJSONToGHComments(cj)
	if len(comments) != 1 {
		t.Fatalf("expected 1 comment (skipping pushed), got %d", len(comments))
	}
	if comments[0]["body"] != "new" {
		t.Errorf("wrong comment kept: %v", comments[0])
	}
}

func TestUpdateHunkyardJSONWithGitHubIDs(t *testing.T) {
	dir := t.TempDir()
	hunkyardPath := filepath.Join(dir, ".hunkyard")

	cj := HunkyardJSON{
		Branch: "main", BaseRef: "abc123", ReviewRound: 1,
		Files: map[string]HunkyardJSONFile{
			"main.go": {
				Status: "modified",
				Comments: []Comment{
					{ID: "c1", StartLine: 1, EndLine: 5, Body: "fix this", GitHubID: 0},
					{ID: "c2", StartLine: 10, EndLine: 10, Body: "also fix", GitHubID: 0},
				},
			},
		},
	}
	data, _ := json.MarshalIndent(cj, "", "  ")
	os.WriteFile(mustMkdirAll(review.ReviewPathsFor(hunkyardPath).Review), data, 0644)

	idMap := map[string]int64{
		"main.go:5":  111,
		"main.go:10": 222,
	}

	err := updateHunkyardJSONWithGitHubIDs(hunkyardPath, idMap, nil)
	if err != nil {
		t.Fatal(err)
	}

	result, _ := os.ReadFile(review.ReviewPathsFor(hunkyardPath).Review)
	var got HunkyardJSON
	json.Unmarshal(result, &got)

	comments := got.Files["main.go"].Comments
	if comments[0].GitHubID != 111 {
		t.Errorf("c1: expected GitHubID=111, got %d", comments[0].GitHubID)
	}
	if comments[1].GitHubID != 222 {
		t.Errorf("c2: expected GitHubID=222, got %d", comments[1].GitHubID)
	}
}

func TestUpdateHunkyardJSONWithGitHubIDs_Replies(t *testing.T) {
	dir := t.TempDir()
	hunkyardPath := filepath.Join(dir, ".hunkyard")

	cj := HunkyardJSON{
		Branch: "main", ReviewRound: 1,
		Files: map[string]HunkyardJSONFile{
			"main.go": {
				Comments: []Comment{
					{
						ID: "c1", EndLine: 5, Body: "fix", GitHubID: 100,
						Replies: []Reply{
							{ID: "c1-r1", Body: "Done, fixed it", GitHubID: 0},
						},
					},
				},
			},
		},
	}
	data, _ := json.MarshalIndent(cj, "", "  ")
	os.WriteFile(mustMkdirAll(review.ReviewPathsFor(hunkyardPath).Review), data, 0644)

	replyIDs := map[replyKey]int64{
		{ParentGHID: 100, BodyPrefix: "Done, fixed it"}: 201,
	}

	err := updateHunkyardJSONWithGitHubIDs(hunkyardPath, nil, replyIDs)
	if err != nil {
		t.Fatal(err)
	}

	result, _ := os.ReadFile(review.ReviewPathsFor(hunkyardPath).Review)
	var got HunkyardJSON
	json.Unmarshal(result, &got)

	reply := got.Files["main.go"].Comments[0].Replies[0]
	if reply.GitHubID != 201 {
		t.Errorf("reply: expected GitHubID=201, got %d", reply.GitHubID)
	}
}

func TestBuildReviewPayload_ApproveNoComments(t *testing.T) {
	data, err := buildReviewPayload(nil, "Looks good!", "APPROVE")
	if err != nil {
		t.Fatalf("buildReviewPayload: %v", err)
	}
	var payload map[string]any
	if err := json.Unmarshal(data, &payload); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if payload["event"] != "APPROVE" {
		t.Errorf("event = %q, want APPROVE", payload["event"])
	}
	if payload["body"] != "Looks good!" {
		t.Errorf("body = %q, want %q", payload["body"], "Looks good!")
	}
	comments, ok := payload["comments"]
	if ok && comments != nil {
		arr, isArr := comments.([]any)
		if isArr && len(arr) != 0 {
			t.Errorf("expected nil or empty comments, got %d", len(arr))
		}
	}
}

func TestTruncateStr(t *testing.T) {
	tests := []struct {
		name string
		s    string
		n    int
		want string
	}{
		{"short ASCII", "hello", 10, "hello"},
		{"exact ASCII", "hello", 5, "hello"},
		{"truncate ASCII", "hello world", 5, "hello"},
		{"empty", "", 5, ""},
		{"zero limit", "hello", 0, ""},
		{"emoji preserved", "Hello 🌍🌎🌏", 8, "Hello 🌍🌎"},
		{"CJK preserved", "日本語テスト", 3, "日本語"},
		{"no mid-rune split", "café", 4, "café"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := truncateStr(tt.s, tt.n)
			if got != tt.want {
				t.Errorf("truncateStr(%q, %d) = %q, want %q", tt.s, tt.n, got, tt.want)
			}
		})
	}
}

func TestCreateGHReview_IDMapping(t *testing.T) {
	t.Run("zip maps IDs by position", func(t *testing.T) {
		comments := []map[string]any{
			{"path": "auth.go", "line": 10, "side": "RIGHT", "body": "fix auth"},
			{"path": "server.go", "line": 42, "side": "RIGHT", "body": "refactor"},
			{"path": "auth.go", "line": 30, "side": "RIGHT", "body": "add test"},
		}

		reviewComments := []struct{ ID int64 }{
			{ID: 1001},
			{ID: 1002},
			{ID: 1003},
		}

		idMap := make(map[string]int64)
		for i, rc := range reviewComments {
			if i < len(comments) {
				path, _ := comments[i]["path"].(string)
				line, _ := comments[i]["line"].(int)
				key := fmt.Sprintf("%s:%d", path, line)
				idMap[key] = rc.ID
			}
		}

		expected := map[string]int64{
			"auth.go:10":   1001,
			"server.go:42": 1002,
			"auth.go:30":   1003,
		}
		for k, v := range expected {
			if idMap[k] != v {
				t.Errorf("idMap[%q] = %d, want %d", k, idMap[k], v)
			}
		}
	})

	t.Run("fewer response items than input", func(t *testing.T) {
		comments := []map[string]any{
			{"path": "a.go", "line": 1, "side": "RIGHT", "body": "fix"},
			{"path": "b.go", "line": 2, "side": "RIGHT", "body": "fix"},
			{"path": "c.go", "line": 3, "side": "RIGHT", "body": "fix"},
		}
		reviewComments := []struct{ ID int64 }{
			{ID: 2001},
			{ID: 2002},
		}

		idMap := make(map[string]int64)
		for i, rc := range reviewComments {
			if i < len(comments) {
				path, _ := comments[i]["path"].(string)
				line, _ := comments[i]["line"].(int)
				key := fmt.Sprintf("%s:%d", path, line)
				idMap[key] = rc.ID
			}
		}

		if idMap["a.go:1"] != 2001 {
			t.Errorf("a.go:1 = %d, want 2001", idMap["a.go:1"])
		}
		if idMap["b.go:2"] != 2002 {
			t.Errorf("b.go:2 = %d, want 2002", idMap["b.go:2"])
		}
		if _, ok := idMap["c.go:3"]; ok {
			t.Error("c.go:3 should not be in map (no response for it)")
		}
	})

	t.Run("more response items than input (should not panic)", func(t *testing.T) {
		comments := []map[string]any{
			{"path": "a.go", "line": 1, "side": "RIGHT", "body": "fix"},
		}
		reviewComments := []struct{ ID int64 }{
			{ID: 3001},
			{ID: 3002},
		}

		idMap := make(map[string]int64)
		for i, rc := range reviewComments {
			if i < len(comments) {
				path, _ := comments[i]["path"].(string)
				line, _ := comments[i]["line"].(int)
				key := fmt.Sprintf("%s:%d", path, line)
				idMap[key] = rc.ID
			}
		}

		if idMap["a.go:1"] != 3001 {
			t.Errorf("a.go:1 = %d, want 3001", idMap["a.go:1"])
		}
		if len(idMap) != 1 {
			t.Errorf("expected 1 entry, got %d", len(idMap))
		}
	})

	t.Run("duplicate path:line overwrites with last match", func(t *testing.T) {
		comments := []map[string]any{
			{"path": "auth.go", "line": 10, "side": "RIGHT", "body": "first"},
			{"path": "auth.go", "line": 10, "side": "RIGHT", "body": "second"},
		}
		reviewComments := []struct{ ID int64 }{
			{ID: 4001},
			{ID: 4002},
		}

		idMap := make(map[string]int64)
		for i, rc := range reviewComments {
			if i < len(comments) {
				path, _ := comments[i]["path"].(string)
				line, _ := comments[i]["line"].(int)
				key := fmt.Sprintf("%s:%d", path, line)
				idMap[key] = rc.ID
			}
		}

		if idMap["auth.go:10"] != 4002 {
			t.Errorf("auth.go:10 = %d, want 4002 (last match wins)", idMap["auth.go:10"])
		}
	})
}

func TestUpdateHunkyardJSONWithGitHubIDs_ReplyMapping(t *testing.T) {
	dir := t.TempDir()
	hunkyardPath := filepath.Join(dir, ".hunkyard")

	cj := HunkyardJSON{
		Branch: "feature", BaseRef: "abc", ReviewRound: 1,
		Files: map[string]HunkyardJSONFile{
			"server.go": {
				Status: "modified",
				Comments: []Comment{
					{
						ID: "c1", StartLine: 42, EndLine: 42, Body: "Fix this",
						GitHubID: 101,
						Replies: []Reply{
							{ID: "c1-r1", Body: "Done, fixed the auth check", GitHubID: 0},
						},
					},
				},
			},
		},
	}
	data, _ := json.MarshalIndent(cj, "", "  ")
	os.WriteFile(mustMkdirAll(review.ReviewPathsFor(hunkyardPath).Review), append(data, '\n'), 0644)

	commentIDs := map[string]int64{}
	replyIDs := map[replyKey]int64{
		{ParentGHID: 101, BodyPrefix: truncateStr("Done, fixed the auth check", 60)}: 5001,
	}

	if err := updateHunkyardJSONWithGitHubIDs(hunkyardPath, commentIDs, replyIDs); err != nil {
		t.Fatalf("updateHunkyardJSONWithGitHubIDs: %v", err)
	}

	data, _ = os.ReadFile(review.ReviewPathsFor(hunkyardPath).Review)
	var result HunkyardJSON
	json.Unmarshal(data, &result)

	cf := result.Files["server.go"]
	if cf.Comments[0].Replies[0].GitHubID != 5001 {
		t.Errorf("reply GitHubID = %d, want 5001", cf.Comments[0].Replies[0].GitHubID)
	}
}

func TestRandomCommentID_Format(t *testing.T) {
	id := randomCommentID()
	if !strings.HasPrefix(id, "c_") || len(id) != 8 {
		t.Errorf("randomCommentID() = %q, want c_ prefix + 6 hex chars", id)
	}
}

func TestRandomReviewCommentID_Format(t *testing.T) {
	id := randomReviewCommentID()
	if !strings.HasPrefix(id, "r_") || len(id) != 8 {
		t.Errorf("randomReviewCommentID() = %q, want r_ prefix + 6 hex chars", id)
	}
}

func TestRandomReplyID_Format(t *testing.T) {
	id := randomReplyID()
	if !strings.HasPrefix(id, "rp_") || len(id) != 9 {
		t.Errorf("randomReplyID() = %q, want rp_ prefix + 6 hex chars", id)
	}
}

func TestParsePushEvent(t *testing.T) {
	tests := []struct {
		flag    string
		want    string
		wantErr bool
	}{
		{"comment", "COMMENT", false},
		{"approve", "APPROVE", false},
		{"request-changes", "REQUEST_CHANGES", false},
		{"", "COMMENT", false},
		{"invalid", "", true},
	}
	for _, tc := range tests {
		got, err := parsePushEvent(tc.flag)
		if tc.wantErr {
			if err == nil {
				t.Errorf("parsePushEvent(%q): expected error", tc.flag)
			}
			continue
		}
		if err != nil {
			t.Errorf("parsePushEvent(%q): %v", tc.flag, err)
			continue
		}
		if got != tc.want {
			t.Errorf("parsePushEvent(%q) = %q, want %q", tc.flag, got, tc.want)
		}
	}
}

func TestDisplayName(t *testing.T) {
	for _, tc := range []struct {
		login, name, want string
	}{
		{"alice", "Alice Liddell", "Alice Liddell"},
		{"alice", "", "alice"},
		{"alice", "   ", "alice"},
		{"", "Alice", "Alice"},
		{"bob", "Bob", "Bob"},
	} {
		if got := displayName(tc.login, tc.name); got != tc.want {
			t.Errorf("displayName(%q, %q) = %q, want %q", tc.login, tc.name, got, tc.want)
		}
	}
}

func TestMergeGHComments_UsesDisplayNameFromCache(t *testing.T) {
	cj := HunkyardJSON{Files: map[string]HunkyardJSONFile{"main.go": {Status: "modified"}}}
	ghComments := []ghComment{
		{ID: 100, Path: "main.go", Line: 5, Side: "RIGHT", Body: "looks good",
			User: struct {
				Login string `json:"login"`
			}{Login: "alice"},
			CreatedAt: "2025-01-01T00:00:00Z"},
	}
	names := userNameCache{"alice": "Alice Liddell"}
	if added := mergeGHCommentsWithNames(&cj, ghComments, names, inheritedScope{}, nil); added != 1 {
		t.Fatalf("added = %d, want 1", added)
	}
	if got := cj.Files["main.go"].Comments[0].Author; got != "Alice Liddell" {
		t.Errorf("Author = %q, want Alice Liddell", got)
	}
}

func TestMergeGHCommentsScoped_StampsHeadAndLayer(t *testing.T) {
	cj := HunkyardJSON{Files: map[string]HunkyardJSONFile{}}
	ghComments := []ghComment{
		{ID: 7, Path: "main.go", Line: 12, Side: "RIGHT", Body: "looks wrong",
			User: struct {
				Login string `json:"login"`
			}{Login: "rev"},
			CreatedAt: "2025-01-01T00:00:00Z"},
	}
	scope := inheritedScope{HeadSHA: "headXYZ", DiffScope: "layer"}
	if added := mergeGHCommentsScoped(&cj, ghComments, scope, nil); added != 1 {
		t.Fatalf("added=%d want 1", added)
	}
	c := cj.Files["main.go"].Comments[0]
	if c.HeadSHA != "headXYZ" {
		t.Errorf("HeadSHA=%q want headXYZ", c.HeadSHA)
	}
	if c.DiffScope != "layer" {
		t.Errorf("DiffScope=%q want layer", c.DiffScope)
	}
}

func TestMergeGHCommentsScoped_NoStampWithEmptyScope(t *testing.T) {
	cj := HunkyardJSON{Files: map[string]HunkyardJSONFile{}}
	ghComments := []ghComment{
		{ID: 8, Path: "main.go", Line: 3, Side: "RIGHT", Body: "x",
			User: struct {
				Login string `json:"login"`
			}{Login: "u"},
			CreatedAt: "2025-01-01T00:00:00Z"},
	}
	mergeGHCommentsScoped(&cj, ghComments, inheritedScope{}, nil)
	c := cj.Files["main.go"].Comments[0]
	if c.HeadSHA != "" || c.DiffScope != "" {
		t.Errorf("comment was stamped despite empty scope: %+v", c)
	}
}

func TestResolvePullScope(t *testing.T) {
	cases := []struct {
		name        string
		daemonFocus *Focus
		diskScope   string
		wantHead    string
		wantScope   string
	}{
		{name: "no daemon, no disk -> empty (legacy)", wantHead: "", wantScope: ""},
		{
			name:        "daemon range/layer -> head + layer",
			daemonFocus: &Focus{Kind: FocusRange, HeadSHA: "abc", DiffScope: DiffScopeLayer},
			wantHead:    "abc", wantScope: "layer",
		},
		{
			name:        "daemon range/full-stack -> still layer (pulls anchor to PR diff)",
			daemonFocus: &Focus{Kind: FocusRange, HeadSHA: "def", DiffScope: DiffScopeFullStack},
			wantHead:    "def", wantScope: "layer",
		},
		{
			name:        "daemon working-tree -> empty",
			daemonFocus: &Focus{Kind: FocusWorkingTree},
			wantHead:    "", wantScope: "",
		},
		{
			name:      "no daemon, disk says layer -> layer with empty head",
			diskScope: "layer",
			wantHead:  "", wantScope: "layer",
		},
		{
			name:      "no daemon, disk says full_stack -> still layer",
			diskScope: "full_stack",
			wantHead:  "", wantScope: "layer",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			withDaemonFocus(t, tc.daemonFocus)
			cj := &HunkyardJSON{ActiveDiffScope: tc.diskScope}
			got := resolvePullScope(cj)
			if got.HeadSHA != tc.wantHead || got.DiffScope != tc.wantScope {
				t.Errorf("got=%+v want head=%q scope=%q", got, tc.wantHead, tc.wantScope)
			}
		})
	}
}

func TestParsePRViewJSON_ForkPR(t *testing.T) {
	if !strings.Contains(prJSONFields, "isCrossRepository") {
		t.Fatalf("prJSONFields missing isCrossRepository: %q", prJSONFields)
	}
	if !strings.Contains(prJSONFields, "headRepository") {
		t.Fatalf("prJSONFields missing headRepository: %q", prJSONFields)
	}
	raw := `{
		"number": 42,
		"url": "https://github.com/upstream/repo/pull/42",
		"title": "fork PR",
		"isDraft": false,
		"state": "OPEN",
		"baseRefName": "main",
		"headRefName": "feature",
		"baseRefOid": "aaaaaaa",
		"headRefOid": "bbbbbbb",
		"isCrossRepository": true,
		"headRepository": {"url": "https://github.com/contributor/repo"},
		"author": {"login": "contributor", "name": "Contributor"},
		"createdAt": "2026-04-30T00:00:00Z"
	}`
	info, err := parsePRViewJSON([]byte(raw))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if !info.IsCrossRepository {
		t.Error("IsCrossRepository false; want true")
	}
	if info.HeadRepoURL != "https://github.com/contributor/repo" {
		t.Errorf("HeadRepoURL=%q want fork URL", info.HeadRepoURL)
	}
}

func TestParsePRViewJSON_SameRepoPR(t *testing.T) {
	raw := `{
		"number": 7,
		"url": "https://github.com/owner/repo/pull/7",
		"isCrossRepository": false,
		"headRepository": {"url": "https://github.com/owner/repo"},
		"baseRefName": "main",
		"headRefName": "feat",
		"author": {"login": "owner"}
	}`
	info, err := parsePRViewJSON([]byte(raw))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if info.IsCrossRepository {
		t.Error("IsCrossRepository true; want false for same-repo PR")
	}
	if info.HeadRepoURL == "" {
		t.Error("HeadRepoURL empty; want owner/repo URL")
	}
}

func TestCollectEditedForPush_DetectsBodyDivergence(t *testing.T) {
	cj := HunkyardJSON{
		Files: map[string]HunkyardJSONFile{
			"a.go": {Comments: []Comment{
				{ID: "c1", GitHubID: 100, Body: "edited", LastPushedBodyHash: bodyHashAtPush("original")},
				{ID: "c2", GitHubID: 0, Body: "new", LastPushedBodyHash: ""},
				{ID: "c3", GitHubID: 101, Body: "current", LastPushedBodyHash: ""},
				{ID: "c4", GitHubID: 102, Body: "same", LastPushedBodyHash: bodyHashAtPush("same")},
				{ID: "c5", GitHubID: 103, Body: "edited", LastPushedBodyHash: bodyHashAtPush("original"), Resolved: true},
				{ID: "c6", GitHubID: 104, Body: "parent", LastPushedBodyHash: bodyHashAtPush("parent"), Replies: []Reply{
					{ID: "r1", GitHubID: 200, Body: "reply edit", LastPushedBodyHash: bodyHashAtPush("reply orig")},
					{ID: "r2", GitHubID: 0, Body: "new reply", LastPushedBodyHash: ""},
				}},
			}},
		},
	}

	edits := collectEditedForPush(cj)
	if len(edits) != 3 {
		t.Fatalf("collectEditedForPush returned %d edits, want 3: %+v", len(edits), edits)
	}

	gotIDs := map[int64]string{}
	for _, e := range edits {
		gotIDs[e.GitHubID] = e.Body
	}
	if gotIDs[100] != "edited" {
		t.Errorf("expected root c1 (id=100) → 'edited', got %q", gotIDs[100])
	}
	if gotIDs[101] != "current" {
		t.Errorf("expected root c3 (id=101) → 'current' (empty hash means PATCH), got %q", gotIDs[101])
	}
	if gotIDs[200] != "reply edit" {
		t.Errorf("expected reply r1 (id=200) → 'reply edit', got %q", gotIDs[200])
	}
}

func TestUpdateHunkyardJSONWithEditedBodies_StampsLastPushedBodyHash(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "review.json")

	cj := HunkyardJSON{
		Files: map[string]HunkyardJSONFile{
			"a.go": {Comments: []Comment{{
				ID: "c1", GitHubID: 500, Body: "edited", LastPushedBodyHash: bodyHashAtPush("original"),
				Replies: []Reply{
					{ID: "r1", GitHubID: 600, Body: "reply edit", LastPushedBodyHash: bodyHashAtPush("reply orig")},
				},
			}}},
		},
	}
	data, err := json.MarshalIndent(cj, "", "  ")
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if err := os.WriteFile(path, data, 0644); err != nil {
		t.Fatalf("write seed: %v", err)
	}

	succeeded := []ghEditForPush{
		{GitHubID: 500, Body: "edited", Path: "a.go"},
		{GitHubID: 600, Body: "reply edit", IsReply: true},
	}
	if err := updateHunkyardJSONWithEditedBodies(path, succeeded); err != nil {
		t.Fatalf("update: %v", err)
	}

	out, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	var got HunkyardJSON
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	c := got.Files["a.go"].Comments[0]
	if want := bodyHashAtPush("edited"); c.LastPushedBodyHash != want {
		t.Errorf("comment LastPushedBodyHash=%q, want %q", c.LastPushedBodyHash, want)
	}
	if want := bodyHashAtPush("reply edit"); c.Replies[0].LastPushedBodyHash != want {
		t.Errorf("reply LastPushedBodyHash=%q, want %q", c.Replies[0].LastPushedBodyHash, want)
	}

	if more := collectEditedForPush(got); len(more) != 0 {
		t.Errorf("after stamping, collectEditedForPush returned %d edits, want 0: %+v", len(more), more)
	}
}

// ghComment carries no PR number or branch ref, so mergeGHComments cannot reject
// "foreign" comments at this layer; the PR-scoping defense lives upstream in the
// caller. This pins that contract so a change to it is a deliberate decision.
func TestMergeGHComments_DoesNotValidatePRProvenance(t *testing.T) {
	cj := HunkyardJSON{
		Branch:  "feature-A",
		BaseRef: "main",
		Files: map[string]HunkyardJSONFile{
			"main.go": {
				Status:   "modified",
				Comments: []Comment{},
			},
		},
	}

	foreign := []ghComment{
		{
			ID: 9999, Path: "main.go", Line: 3, Side: "RIGHT",
			Body: "comment from a different PR",
			User: struct {
				Login string `json:"login"`
			}{Login: "stranger"},
			CreatedAt: "2025-01-01T00:00:00Z",
		},
	}

	added := mergeGHComments(&cj, foreign)
	if added != 1 {
		t.Fatalf("merge added = %d, want 1 (merge is metadata-blind by design); "+
			"if this dropped to 0 because a defense was added, update the test", added)
	}

	cf := cj.Files["main.go"]
	if len(cf.Comments) != 1 {
		t.Fatalf("expected 1 merged comment, got %d", len(cf.Comments))
	}
	if cf.Comments[0].Body != "comment from a different PR" {
		t.Errorf("merged body = %q", cf.Comments[0].Body)
	}
}

func TestZeroGitHubID_TreatedAsNotPushed(t *testing.T) {
	t.Run("root_zero_is_pushed", func(t *testing.T) {
		cj := HunkyardJSON{
			Files: map[string]HunkyardJSONFile{
				"a.go": {Comments: []Comment{
					{ID: "c1", StartLine: 1, EndLine: 1, Body: "local-only", GitHubID: 0},
				}},
			},
		}
		out := hunkyardJSONToGHComments(cj)
		if len(out) != 1 {
			t.Fatalf("GitHubID==0 root must be pushed; got %d entries", len(out))
		}
	})

	t.Run("root_nonzero_is_skipped", func(t *testing.T) {
		cj := HunkyardJSON{
			Files: map[string]HunkyardJSONFile{
				"a.go": {Comments: []Comment{
					{ID: "c1", StartLine: 1, EndLine: 1, Body: "already on GH", GitHubID: 7},
				}},
			},
		}
		out := hunkyardJSONToGHComments(cj)
		if len(out) != 0 {
			t.Fatalf("GitHubID!=0 root must be skipped; got %d entries", len(out))
		}
	})

	t.Run("reply_with_zero_parent_skipped", func(t *testing.T) {
		cf := HunkyardJSONFile{Comments: []Comment{
			{ID: "c1", GitHubID: 0, Body: "local root", Replies: []Reply{
				{ID: "rp1", GitHubID: 0, Body: "local reply"},
			}},
		}}
		got := collectNewRepliesForPush(cf, nil)
		if len(got) != 0 {
			t.Fatalf("reply with GitHubID==0 parent must be skipped; got %d", len(got))
		}
	})

	t.Run("reply_with_nonzero_parent_zero_self_pushed", func(t *testing.T) {
		cf := HunkyardJSONFile{Comments: []Comment{
			{ID: "c1", GitHubID: 100, Body: "remote root", Replies: []Reply{
				{ID: "rp1", GitHubID: 0, Body: "new local reply"},
			}},
		}}
		got := collectNewRepliesForPush(cf, nil)
		if len(got) != 1 {
			t.Fatalf("reply (GitHubID==0, parent!=0) must be queued; got %d", len(got))
		}
		if got[0].ParentGHID != 100 || got[0].Body != "new local reply" {
			t.Errorf("queued reply = %+v", got[0])
		}
	})

	t.Run("reply_with_nonzero_parent_nonzero_self_skipped", func(t *testing.T) {
		cf := HunkyardJSONFile{Comments: []Comment{
			{ID: "c1", GitHubID: 100, Body: "remote root", Replies: []Reply{
				{ID: "rp1", GitHubID: 200, Body: "remote reply"},
			}},
		}}
		got := collectNewRepliesForPush(cf, nil)
		if len(got) != 0 {
			t.Fatalf("reply with GitHubID!=0 must be skipped; got %d", len(got))
		}
	})
}

func TestCollectDeletesForPush_ReturnsPendingList(t *testing.T) {
	cj := HunkyardJSON{
		PendingRemoteDeletes: []session.RemoteRef{
			{Forge: "github", CommentID: 100},
			{Forge: "github", CommentID: 200},
			{Forge: "github", CommentID: 300},
		},
		Files: map[string]HunkyardJSONFile{},
	}
	got := collectDeletesForPush(cj)
	if len(got) != 3 || got[0] != 100 || got[1] != 200 || got[2] != 300 {
		t.Fatalf("collectDeletesForPush = %v, want [100 200 300]", got)
	}

	got[0] = 999
	if cj.PendingRemoteDeletes[0].CommentID != 100 {
		t.Errorf("caller mutation leaked back into cj.PendingRemoteDeletes")
	}

	if x := collectDeletesForPush(HunkyardJSON{}); x != nil {
		t.Errorf("empty pending list should return nil, got %v", x)
	}
}

func TestUpdateHunkyardJSONAfterDeletes_DrainsPendingList(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	reviewPath := filepath.Join(dir, "review.json")

	cj := HunkyardJSON{
		PendingRemoteDeletes: []session.RemoteRef{
			{Forge: "github", CommentID: 100},
			{Forge: "github", CommentID: 101},
			{Forge: "github", CommentID: 102},
		},
		Files: map[string]HunkyardJSONFile{},
	}
	data, err := json.MarshalIndent(cj, "", "  ")
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if err := os.WriteFile(reviewPath, data, 0644); err != nil {
		t.Fatalf("seed: %v", err)
	}

	if err := updateHunkyardJSONAfterDeletes(dir, []int64{100, 102}); err != nil {
		t.Fatalf("update: %v", err)
	}

	out, err := os.ReadFile(reviewPath)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	var got HunkyardJSON
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	refs := session.GitHubRemoteDeletes(got)
	if len(refs) != 1 || refs[0].CommentID != 101 {
		t.Errorf("GitHub remote deletes after drain = %v, want [101]", refs)
	}
}

func TestUpdateHunkyardJSONAfterDeletes_FullDrainOmitsField(t *testing.T) {
	dir := t.TempDir()
	reviewPath := filepath.Join(dir, "review.json")
	cj := HunkyardJSON{PendingRemoteDeletes: []session.RemoteRef{{Forge: "github", CommentID: 42}}, Files: map[string]HunkyardJSONFile{}}
	data, _ := json.MarshalIndent(cj, "", "  ")
	if err := os.WriteFile(reviewPath, data, 0644); err != nil {
		t.Fatalf("seed: %v", err)
	}
	if err := updateHunkyardJSONAfterDeletes(dir, []int64{42}); err != nil {
		t.Fatalf("update: %v", err)
	}
	raw, _ := os.ReadFile(reviewPath)
	if strings.Contains(string(raw), "pending_remote_deletes") {
		t.Errorf("pending_remote_deletes still present after full drain:\n%s", raw)
	}
}

func TestMergeRootComment_SkipsPendingDelete(t *testing.T) {
	cj := HunkyardJSON{
		PendingRemoteDeletes: []session.RemoteRef{{Forge: "github", CommentID: 999}},
		Files: map[string]HunkyardJSONFile{
			"a.go": {Status: "modified", Comments: []Comment{}},
		},
	}
	gc := []ghComment{{
		ID: 999, Path: "a.go", Line: 5, Side: "RIGHT",
		Body: "should not resurrect",
		User: struct {
			Login string `json:"login"`
		}{Login: "alice"},
	}}
	added := mergeGHCommentsWithNames(&cj, gc, userNameCache{"alice": "alice"}, inheritedScope{}, nil)
	if added != 0 {
		t.Errorf("merge re-imported pending-delete comment (added=%d, want 0)", added)
	}
	if cf := cj.Files["a.go"]; len(cf.Comments) != 0 {
		t.Errorf("expected zero comments after merge, got %+v", cf.Comments)
	}
}

func TestMergeOrphanReplies_SkipsPendingDelete(t *testing.T) {
	cj := HunkyardJSON{
		PendingRemoteDeletes: []session.RemoteRef{{Forge: "github", CommentID: 777}},
		Files: map[string]HunkyardJSONFile{
			"a.go": {Status: "modified", Comments: []Comment{
				{ID: "c1", GitHubID: 500, Body: "parent", StartLine: 5, EndLine: 5, Author: "alice"},
			}},
		},
	}
	gc := []ghComment{{
		ID: 777, Path: "a.go", Line: 5, Side: "RIGHT",
		Body: "deleted reply",
		User: struct {
			Login string `json:"login"`
		}{Login: "alice"},
		InReplyToID: 500,
	}}
	mergeGHCommentsWithNames(&cj, gc, userNameCache{"alice": "alice"}, inheritedScope{}, nil)
	cf := cj.Files["a.go"]
	if len(cf.Comments) != 1 || len(cf.Comments[0].Replies) != 0 {
		t.Errorf("expected parent with no replies; got %+v", cf.Comments)
	}
}

func TestParseGHIncludeStatus(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want int
	}{
		{"http2 204", "HTTP/2 204\nDate: ...\n\n", 204},
		{"http1.1 200", "HTTP/1.1 200 OK\n\n", 200},
		{"http2 404", "HTTP/2 404\n\n{}", 404},
		{"http2 403", "HTTP/2 403\n\n{}", 403},
		{"empty", "", 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := parseGHIncludeStatus([]byte(tc.in)); got != tc.want {
				t.Errorf("parseGHIncludeStatus(%q) = %d, want %d", tc.in, got, tc.want)
			}
		})
	}
}

func installFakeGHForDelete(t *testing.T, statusLine string, exitNonZero bool) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fake-gh shim is a POSIX shell script; not portable to Windows")
	}
	dir := t.TempDir()
	exit := "0"
	if exitNonZero {
		exit = "1"
	}
	script := "#!/bin/sh\nprintf '%s\\n\\n' '" + statusLine + "'\nexit " + exit + "\n"
	fakeGH := filepath.Join(dir, "gh")
	if err := os.WriteFile(fakeGH, []byte(script), 0755); err != nil {
		t.Fatalf("write fake gh: %v", err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestDeleteGHComment_StatusHandling(t *testing.T) {
	cases := []struct {
		name        string
		statusLine  string
		exitNonZero bool
		wantStatus  int
		wantErr     bool
	}{
		{"204_no_content", "HTTP/2 204", false, 204, false},
		{"404_already_gone", "HTTP/2 404", true, 404, false},
		{"403_not_author", "HTTP/2 403", true, 403, false},
		{"500_server_error", "HTTP/2 500", true, 500, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			installFakeGHForDelete(t, tc.statusLine, tc.exitNonZero)
			status, err := deleteGHComment(42)
			if status != tc.wantStatus {
				t.Errorf("status = %d, want %d", status, tc.wantStatus)
			}
			if (err != nil) != tc.wantErr {
				t.Errorf("err = %v, wantErr = %v", err, tc.wantErr)
			}
		})
	}
}

func TestThreadResolvedForRoot(t *testing.T) {
	for _, tc := range []struct {
		name           string
		rootID         int64
		replies        []ghComment
		threadResolved map[int64]bool
		wantResolved   bool
		wantPresent    bool
	}{
		{
			name:           "nil map returns absent",
			rootID:         1,
			threadResolved: nil,
			wantPresent:    false,
		},
		{
			name:           "root hit takes precedence",
			rootID:         1,
			replies:        []ghComment{{ID: 2}},
			threadResolved: map[int64]bool{1: true, 2: false},
			wantResolved:   true,
			wantPresent:    true,
		},
		{
			name:           "reply fallback when root missing",
			rootID:         1,
			replies:        []ghComment{{ID: 2}},
			threadResolved: map[int64]bool{2: true},
			wantResolved:   true,
			wantPresent:    true,
		},
		{
			name:           "neither root nor reply -> absent",
			rootID:         1,
			replies:        []ghComment{{ID: 2}},
			threadResolved: map[int64]bool{99: true},
			wantPresent:    false,
		},
		{
			name:           "explicit unresolved is present=true",
			rootID:         1,
			threadResolved: map[int64]bool{1: false},
			wantResolved:   false,
			wantPresent:    true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gotResolved, gotPresent := threadResolvedForRoot(tc.rootID, tc.replies, tc.threadResolved)
			if gotResolved != tc.wantResolved || gotPresent != tc.wantPresent {
				t.Errorf("got (%v,%v), want (%v,%v)",
					gotResolved, gotPresent, tc.wantResolved, tc.wantPresent)
			}
		})
	}
}

func TestMergeGHComments_ThreadResolved_NewComment(t *testing.T) {
	cj := HunkyardJSON{Files: map[string]HunkyardJSONFile{}, ReviewRound: 3}
	ghComments := []ghComment{
		{ID: 42, Path: "main.go", Line: 5, Side: "RIGHT", Body: "decide", CreatedAt: "2025-01-01T00:00:00Z",
			User: struct {
				Login string `json:"login"`
			}{Login: "alice"}},
	}
	threadResolved := map[int64]bool{42: true}
	added := mergeGHCommentsWithNames(&cj, ghComments, userNameCache{"alice": "alice"}, inheritedScope{}, threadResolved)
	if added != 1 {
		t.Fatalf("added = %d, want 1", added)
	}
	c := cj.Files["main.go"].Comments[0]
	if !c.Resolved {
		t.Errorf("Resolved = false, want true")
	}
	if c.ResolvedRound != 3 {
		t.Errorf("ResolvedRound = %d, want 3", c.ResolvedRound)
	}
}

func TestMergeGHComments_ThreadResolved_ExistingDedupedComment(t *testing.T) {
	cj := HunkyardJSON{
		ReviewRound: 4,
		Files: map[string]HunkyardJSONFile{
			"main.go": {
				Status: "modified",
				Comments: []Comment{
					{ID: "c1", GitHubID: 42, Author: "alice", Body: "decide",
						StartLine: 5, EndLine: 5, Resolved: false},
				},
			},
		},
	}
	ghComments := []ghComment{
		{ID: 42, Path: "main.go", Line: 5, Side: "RIGHT", Body: "decide", CreatedAt: "2025-01-01T00:00:00Z",
			User: struct {
				Login string `json:"login"`
			}{Login: "alice"}},
	}
	threadResolved := map[int64]bool{42: true}
	added := mergeGHCommentsWithNames(&cj, ghComments, userNameCache{"alice": "alice"}, inheritedScope{}, threadResolved)
	if added != 1 {
		t.Fatalf("added = %d, want 1 (resolution flip should be counted)", added)
	}
	c := cj.Files["main.go"].Comments[0]
	if !c.Resolved {
		t.Errorf("Resolved = false, want true")
	}
	if c.ResolvedRound != 4 {
		t.Errorf("ResolvedRound = %d, want 4 (cj.ReviewRound)", c.ResolvedRound)
	}
}

func TestMergeGHComments_ThreadUnresolved_DoesNotClobberLocallyResolved(t *testing.T) {
	cj := HunkyardJSON{
		ReviewRound: 5,
		Files: map[string]HunkyardJSONFile{
			"main.go": {
				Status: "modified",
				Comments: []Comment{
					{ID: "c1", GitHubID: 42, Author: "alice", Body: "decide",
						StartLine: 5, EndLine: 5, Resolved: true, ResolvedRound: 2},
				},
			},
		},
	}
	ghComments := []ghComment{
		{ID: 42, Path: "main.go", Line: 5, Side: "RIGHT", Body: "decide", CreatedAt: "2025-01-01T00:00:00Z",
			User: struct {
				Login string `json:"login"`
			}{Login: "alice"}},
	}
	threadResolved := map[int64]bool{42: false}
	added := mergeGHCommentsWithNames(&cj, ghComments, userNameCache{"alice": "alice"}, inheritedScope{}, threadResolved)
	if added != 0 {
		t.Errorf("added = %d, want 0 (no-op when remote is unresolved and local is resolved)", added)
	}
	c := cj.Files["main.go"].Comments[0]
	if !c.Resolved {
		t.Errorf("Resolved = false, want true (local resolution must not be clobbered)")
	}
	if c.ResolvedRound != 2 {
		t.Errorf("ResolvedRound = %d, want 2 (preserved from prior local resolve)", c.ResolvedRound)
	}
}

func TestMergeGHComments_NilThreadMap_NoOp(t *testing.T) {
	cj := HunkyardJSON{Files: map[string]HunkyardJSONFile{}, ReviewRound: 1}
	ghComments := []ghComment{
		{ID: 7, Path: "main.go", Line: 3, Side: "RIGHT", Body: "x", CreatedAt: "2025-01-01T00:00:00Z",
			User: struct {
				Login string `json:"login"`
			}{Login: "u"}},
	}
	mergeGHCommentsWithNames(&cj, ghComments, userNameCache{"u": "u"}, inheritedScope{}, nil)
	c := cj.Files["main.go"].Comments[0]
	if c.Resolved {
		t.Errorf("Resolved = true, want false (nil thread map must not set resolved)")
	}
	if c.ResolvedRound != 0 {
		t.Errorf("ResolvedRound = %d, want 0", c.ResolvedRound)
	}
}

func TestMergeGHComments_ThreadResolvedViaReplyID(t *testing.T) {
	cj := HunkyardJSON{Files: map[string]HunkyardJSONFile{}, ReviewRound: 2}
	ghComments := []ghComment{
		{ID: 42, Path: "main.go", Line: 5, Side: "RIGHT", Body: "root", CreatedAt: "2025-01-01T00:00:00Z",
			User: struct {
				Login string `json:"login"`
			}{Login: "alice"}},
		{ID: 43, Path: "main.go", Line: 5, Side: "RIGHT", Body: "reply", CreatedAt: "2025-01-01T00:01:00Z",
			User: struct {
				Login string `json:"login"`
			}{Login: "bob"}, InReplyToID: 42},
	}
	threadResolved := map[int64]bool{43: true}
	mergeGHCommentsWithNames(&cj, ghComments, userNameCache{"alice": "alice", "bob": "bob"}, inheritedScope{}, threadResolved)
	c := cj.Files["main.go"].Comments[0]
	if !c.Resolved {
		t.Errorf("Resolved = false, want true (lookup must fall back to reply databaseID)")
	}
	if c.ResolvedRound != 2 {
		t.Errorf("ResolvedRound = %d, want 2", c.ResolvedRound)
	}
}

func TestShortSHAString(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"abc1234567890", "abc1234"},
		{"abc1234", "abc1234"},
		{"ab", "ab"},
		{"", ""},
	}
	for _, tc := range cases {
		t.Run(tc.in, func(t *testing.T) {
			if got := shortSHAString(tc.in); got != tc.want {
				t.Errorf("shortSHAString(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestBodyHashAtPush(t *testing.T) {
	h1 := bodyHashAtPush("hello")
	h2 := bodyHashAtPush("hello")
	h3 := bodyHashAtPush("world")
	if h1 != h2 {
		t.Errorf("hash not deterministic: %q vs %q", h1, h2)
	}
	if h1 == h3 {
		t.Errorf("different bodies produced same hash: %q", h1)
	}
	if len(h1) != 16 {
		t.Errorf("hash length = %d, want 16", len(h1))
	}
}

func TestUpdateHunkyardJSONWithEditedBodies_ExportedWrapper(t *testing.T) {
	dir := t.TempDir()
	hunkyardPath := filepath.Join(dir, "review.json")

	cj := HunkyardJSON{
		Files: map[string]HunkyardJSONFile{
			"a.go": {Comments: []Comment{{
				ID: "c1", GitHubID: 500, Body: "edited", LastPushedBodyHash: bodyHashAtPush("original"),
				Replies: []Reply{
					{ID: "r1", GitHubID: 600, Body: "reply edit", LastPushedBodyHash: bodyHashAtPush("reply orig")},
				},
			}}},
		},
	}
	data, err := json.MarshalIndent(cj, "", "  ")
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if err := os.WriteFile(hunkyardPath, data, 0644); err != nil {
		t.Fatalf("write seed: %v", err)
	}

	succeeded := []GhEditForPush{
		{GitHubID: 500, Body: "edited", Path: "a.go"},
		{GitHubID: 600, Body: "reply edit", IsReply: true},
	}
	if err := UpdateHunkyardJSONWithEditedBodies(hunkyardPath, succeeded); err != nil {
		t.Fatalf("UpdateHunkyardJSONWithEditedBodies: %v", err)
	}

	out, err := os.ReadFile(hunkyardPath)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	var got HunkyardJSON
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	c := got.Files["a.go"].Comments[0]
	if want := bodyHashAtPush("edited"); c.LastPushedBodyHash != want {
		t.Errorf("comment LastPushedBodyHash=%q, want %q", c.LastPushedBodyHash, want)
	}
	if want := bodyHashAtPush("reply edit"); c.Replies[0].LastPushedBodyHash != want {
		t.Errorf("reply LastPushedBodyHash=%q, want %q", c.Replies[0].LastPushedBodyHash, want)
	}
}

func TestPRListCache_CacheHit(t *testing.T) {
	c := &PRListCache{}
	c.SeedForTest([]PRSummary{{Number: 1, Title: "Seeded"}})
	got, err := c.Get()
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if len(got) != 1 || got[0].Number != 1 {
		t.Errorf("got %+v, want seeded summary", got)
	}
}

func TestGHAPIErrorDetail(t *testing.T) {
	tests := []struct {
		name   string
		stdout string
		want   string
	}{
		{
			name:   "string errors from a 422 review create",
			stdout: `{"message":"Unprocessable Entity","errors":["Line could not be resolved"],"documentation_url":"https://docs.github.com/rest/pulls/reviews#create-a-review-for-a-pull-request","status":"422"}`,
			want:   "Line could not be resolved",
		},
		{
			name:   "object errors with message and with field+code",
			stdout: `{"message":"Validation Failed","errors":[{"resource":"PullRequestReviewComment","message":"commit_id is not part of the pull request"},{"resource":"PullRequestReviewComment","field":"path","code":"invalid"}]}`,
			want:   "commit_id is not part of the pull request; path invalid",
		},
		{name: "no errors list", stdout: `{"message":"Not Found"}`, want: ""},
		{name: "not json", stdout: "plain text", want: ""},
		{name: "empty", stdout: "", want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ghAPIErrorDetail([]byte(tt.stdout)); got != tt.want {
				t.Errorf("ghAPIErrorDetail() = %q, want %q", got, tt.want)
			}
		})
	}
}
