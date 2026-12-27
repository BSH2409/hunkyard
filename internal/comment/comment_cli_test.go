package comment

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BSH2409/hunkyard/internal/review"
	"github.com/BSH2409/hunkyard/internal/session"
	"github.com/BSH2409/hunkyard/internal/testutil"
	"github.com/BSH2409/hunkyard/internal/vcs"
)

func reviewFolder(t *testing.T, dataRoot string) string {
	t.Helper()
	path, err := review.ResolveReviewPath(dataRoot)
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func TestAddCommentToHunkyardJSON_RejectsPathTraversal(t *testing.T) {
	dir := t.TempDir()
	if err := exec.Command("git", "init", dir).Run(); err != nil {
		t.Fatalf("git init: %v", err)
	}
	t.Chdir(dir)

	err := addCommentToHunkyardJSONAtPath("../../../etc/passwd", 1, 1, "bad", "", reviewFolder(t, ""), session.InheritedScope{})
	if err == nil {
		t.Fatal("expected error for path traversal, got nil")
	}
	if !strings.Contains(err.Error(), "must be relative and within the repository") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestAddCommentToHunkyardJSON_RejectsAbsolutePath(t *testing.T) {
	dir := t.TempDir()
	if err := exec.Command("git", "init", dir).Run(); err != nil {
		t.Fatalf("git init: %v", err)
	}
	t.Chdir(dir)

	err := addCommentToHunkyardJSONAtPath("/etc/passwd", 1, 1, "bad", "", reviewFolder(t, ""), session.InheritedScope{})
	if err == nil {
		t.Fatal("expected error for absolute path, got nil")
	}
}

func TestAddCommentToHunkyardJSON_CreatesNewFile(t *testing.T) {
	dir := t.TempDir()

	if err := exec.Command("git", "init", dir).Run(); err != nil {
		t.Fatalf("git init: %v", err)
	}

	t.Chdir(dir)

	err := addCommentToHunkyardJSONAtPath("main.go", 10, 15, "Fix this bug", "", reviewFolder(t, dir), session.InheritedScope{})
	if err != nil {
		t.Fatalf("addCommentToHunkyardJSON: %v", err)
	}

	data, err := os.ReadFile(filepath.Join(reviewFolder(t, dir), "review.json"))
	if err != nil {
		t.Fatalf("read .hunkyard.json: %v", err)
	}
	var cj HunkyardJSON
	if err := json.Unmarshal(data, &cj); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	cf, ok := cj.Files["main.go"]
	if !ok {
		t.Fatal("expected main.go in files")
	}
	if len(cf.Comments) != 1 {
		t.Fatalf("expected 1 comment, got %d", len(cf.Comments))
	}
	if !strings.HasPrefix(cf.Comments[0].ID, "c_") || len(cf.Comments[0].ID) != 8 {
		t.Errorf("ID = %q, want c_ prefix + 6 hex chars", cf.Comments[0].ID)
	}
	if cf.Comments[0].StartLine != 10 || cf.Comments[0].EndLine != 15 {
		t.Errorf("lines = %d-%d, want 10-15", cf.Comments[0].StartLine, cf.Comments[0].EndLine)
	}
	if cf.Comments[0].Body != "Fix this bug" {
		t.Errorf("Body = %q", cf.Comments[0].Body)
	}
}

func TestAddCommentToHunkyardJSON_AppendsToExisting(t *testing.T) {
	dir := t.TempDir()
	if err := exec.Command("git", "init", dir).Run(); err != nil {
		t.Fatalf("git init: %v", err)
	}
	t.Chdir(dir)

	if err := addCommentToHunkyardJSONAtPath("main.go", 1, 1, "First", "", reviewFolder(t, dir), session.InheritedScope{}); err != nil {
		t.Fatalf("first add: %v", err)
	}
	if err := addCommentToHunkyardJSONAtPath("main.go", 20, 20, "Second", "", reviewFolder(t, dir), session.InheritedScope{}); err != nil {
		t.Fatalf("second add: %v", err)
	}

	data, _ := os.ReadFile(filepath.Join(reviewFolder(t, dir), "review.json"))
	var cj HunkyardJSON
	json.Unmarshal(data, &cj)

	cf := cj.Files["main.go"]
	if len(cf.Comments) != 2 {
		t.Fatalf("expected 2 comments, got %d", len(cf.Comments))
	}
	if cf.Comments[0].ID == cf.Comments[1].ID {
		t.Errorf("comment IDs should be unique, both = %q", cf.Comments[0].ID)
	}
}

func TestAddCommentToHunkyardJSON_MultipleFiles(t *testing.T) {
	dir := t.TempDir()
	if err := exec.Command("git", "init", dir).Run(); err != nil {
		t.Fatalf("git init: %v", err)
	}
	t.Chdir(dir)

	addCommentToHunkyardJSONAtPath("main.go", 1, 1, "Comment on main", "", reviewFolder(t, dir), session.InheritedScope{})
	addCommentToHunkyardJSONAtPath("auth.go", 5, 10, "Comment on auth", "", reviewFolder(t, dir), session.InheritedScope{})

	data, _ := os.ReadFile(filepath.Join(reviewFolder(t, dir), "review.json"))
	var cj HunkyardJSON
	json.Unmarshal(data, &cj)

	if len(cj.Files) != 2 {
		t.Fatalf("expected 2 files, got %d", len(cj.Files))
	}
	if _, ok := cj.Files["main.go"]; !ok {
		t.Error("missing main.go")
	}
	if _, ok := cj.Files["auth.go"]; !ok {
		t.Error("missing auth.go")
	}
}

func TestAddCommentToHunkyardJSON_FileMode_NoGitRepo(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)

	err := addCommentToHunkyardJSONAtPath("main.go", 5, 5, "File mode comment", "", reviewFolder(t, dir), session.InheritedScope{})
	if err != nil {
		t.Fatalf("addCommentToHunkyardJSON: %v", err)
	}

	data, err := os.ReadFile(filepath.Join(reviewFolder(t, dir), "review.json"))
	if err != nil {
		t.Fatalf("read .hunkyard.json: %v", err)
	}
	var cj HunkyardJSON
	if err := json.Unmarshal(data, &cj); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	cf, ok := cj.Files["main.go"]
	if !ok {
		t.Fatal("expected main.go in files")
	}
	if len(cf.Comments) != 1 {
		t.Fatalf("expected 1 comment, got %d", len(cf.Comments))
	}
	if cf.Comments[0].Body != "File mode comment" {
		t.Errorf("body = %q", cf.Comments[0].Body)
	}
}

func TestAddCommentToHunkyardJSON_FileMode_PathRelativeToCWD(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)

	addCommentToHunkyardJSONAtPath("src/auth.go", 10, 10, "comment", "", reviewFolder(t, dir), session.InheritedScope{})

	data, _ := os.ReadFile(filepath.Join(reviewFolder(t, dir), "review.json"))
	var cj HunkyardJSON
	json.Unmarshal(data, &cj)

	if _, ok := cj.Files["src/auth.go"]; !ok {
		t.Error("expected path stored as src/auth.go")
	}
}

func TestAddCommentToHunkyardJSON_OutputDir(t *testing.T) {
	repoDir := t.TempDir()
	if err := exec.Command("git", "init", repoDir).Run(); err != nil {
		t.Fatalf("git init: %v", err)
	}
	outputDir := t.TempDir()

	t.Chdir(repoDir)

	if err := addCommentToHunkyardJSONAtPath("main.go", 1, 1, "custom output dir", "", reviewFolder(t, outputDir), session.InheritedScope{}); err != nil {
		t.Fatalf("addCommentToHunkyardJSON: %v", err)
	}

	if _, err := os.Stat(repoDir + "/.hunkyard.json"); err == nil {
		t.Error(".hunkyard.json should not be written to repo root when --output is set")
	}

	data, err := os.ReadFile(filepath.Join(reviewFolder(t, outputDir), "review.json"))
	if err != nil {
		t.Fatalf("expected review under output data root: %v", err)
	}
	var cj HunkyardJSON
	json.Unmarshal(data, &cj)
	if _, ok := cj.Files["main.go"]; !ok {
		t.Error("expected main.go comment under output data root")
	}
}

func TestAddCommentToHunkyardJSON_RespectsBaseBranchConfig(t *testing.T) {
	dir := t.TempDir()

	vcs.ResetDefaultBranchOnceForTest()
	vcs.SetDefaultBranchOverride("")
	defer func() {
		vcs.SetDefaultBranchOverride("")
		vcs.ResetDefaultBranchOnceForTest()
	}()

	runCmd := func(args ...string) {
		cmd := exec.Command(args[0], args[1:]...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=t@t.com",
			"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=t@t.com",
		)
		if err := cmd.Run(); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
	}
	runCmd("git", "init", "-b", "main", dir)
	runCmd("git", "-C", dir, "commit", "--allow-empty", "-m", "initial")

	runCmd("git", "-C", dir, "checkout", "-b", "base")
	testutil.WriteFile(t, dir+"/base.go", "package main\n")
	runCmd("git", "-C", dir, "add", "base.go")
	runCmd("git", "-C", dir, "commit", "-m", "base commit")

	runCmd("git", "-C", dir, "checkout", "-b", "feature")
	testutil.WriteFile(t, dir+"/feature.go", "package main\n")
	runCmd("git", "-C", dir, "add", "feature.go")
	runCmd("git", "-C", dir, "commit", "-m", "feature commit")

	testutil.WriteFile(t, dir+"/.hunkyard.config.json", `{"base_branch": "base"}`)

	t.Chdir(dir)

	if err := addCommentToHunkyardJSONAtPath("feature.go", 1, 1, "test comment", "", reviewFolder(t, dir), session.InheritedScope{}); err != nil {
		t.Fatalf("addCommentToHunkyardJSON: %v", err)
	}

	data, err := os.ReadFile(filepath.Join(reviewFolder(t, dir), "review.json"))
	if err != nil {
		t.Fatalf("read .hunkyard.json: %v", err)
	}
	var cj HunkyardJSON
	if err := json.Unmarshal(data, &cj); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	if cj.BaseRef == "" {
		t.Error("BaseRef should be non-empty when base_branch is set in config")
	}
}

func TestAddReplyToHunkyardJSON(t *testing.T) {
	dir := t.TempDir()
	cj := HunkyardJSON{
		Branch:      "main",
		ReviewRound: 1,
		Files: map[string]session.HunkyardJSONFile{
			"test.md": {
				Status: "modified",
				Comments: []Comment{
					{ID: "c1", StartLine: 1, EndLine: 1, Body: "Fix this", CreatedAt: "2025-01-01T00:00:00Z", UpdatedAt: "2025-01-01T00:00:00Z"},
				},
			},
		},
	}
	data, _ := json.MarshalIndent(cj, "", "  ")
	os.WriteFile(session.MustMkdirAll(filepath.Join(reviewFolder(t, dir), "review.json")), data, 0644)

	err := addReplyToHunkyardJSONAtPathWithRedirect("c1", "Done, fixed it", "", false, reviewFolder(t, dir), "", true)
	if err != nil {
		t.Fatal(err)
	}

	data, _ = os.ReadFile(filepath.Join(reviewFolder(t, dir), "review.json"))
	var result HunkyardJSON
	json.Unmarshal(data, &result)

	comments := result.Files["test.md"].Comments
	if len(comments[0].Replies) != 1 {
		t.Fatalf("expected 1 reply, got %d", len(comments[0].Replies))
	}
	if comments[0].Replies[0].Body != "Done, fixed it" {
		t.Errorf("reply body = %q", comments[0].Replies[0].Body)
	}
	if comments[0].Resolved {
		t.Error("comment should not be resolved without --resolve")
	}
}

func TestAddReplyToHunkyardJSON_WithResolve(t *testing.T) {
	dir := t.TempDir()
	cj := HunkyardJSON{
		Branch:      "main",
		ReviewRound: 1,
		Files: map[string]session.HunkyardJSONFile{
			"test.md": {
				Status:   "modified",
				Comments: []Comment{{ID: "c1", StartLine: 1, EndLine: 1, Body: "Fix"}},
			},
		},
	}
	data, _ := json.MarshalIndent(cj, "", "  ")
	os.WriteFile(session.MustMkdirAll(filepath.Join(reviewFolder(t, dir), "review.json")), data, 0644)

	err := addReplyToHunkyardJSONAtPathWithRedirect("c1", "Split the function", "agent", true, reviewFolder(t, dir), "", true)
	if err != nil {
		t.Fatal(err)
	}

	data, _ = os.ReadFile(filepath.Join(reviewFolder(t, dir), "review.json"))
	var result HunkyardJSON
	json.Unmarshal(data, &result)

	if !result.Files["test.md"].Comments[0].Resolved {
		t.Error("comment should be resolved with --resolve")
	}
}

func TestAddReplyToHunkyardJSON_NotFound(t *testing.T) {
	dir := t.TempDir()
	cj := HunkyardJSON{
		Branch:      "main",
		ReviewRound: 1,
		Files: map[string]session.HunkyardJSONFile{
			"test.md": {
				Status:   "modified",
				Comments: []Comment{{ID: "c1", StartLine: 1, EndLine: 1, Body: "Fix"}},
			},
		},
	}
	data, _ := json.MarshalIndent(cj, "", "  ")
	os.WriteFile(session.MustMkdirAll(filepath.Join(reviewFolder(t, dir), "review.json")), data, 0644)

	err := addReplyToHunkyardJSONAtPathWithRedirect("c99", "reply", "agent", false, reviewFolder(t, dir), "", true)
	if err == nil {
		t.Fatal("expected error for missing comment")
	}
	if !strings.Contains(err.Error(), "not found") {
		t.Errorf("error = %q, want 'not found'", err.Error())
	}
}

func TestAddReplyToHunkyardJSON_FallbackByCommentID(t *testing.T) {
	home := t.TempDir()
	testutil.SetHome(t, home)

	reviewDir := filepath.Join(home, ".hunkyard", "reviews")
	os.MkdirAll(reviewDir, 0755)
	targetCJ := HunkyardJSON{
		Branch:      "feat",
		ReviewRound: 1,
		Files: map[string]session.HunkyardJSONFile{
			"main.go": {
				Status: "modified",
				Comments: []Comment{
					{ID: "c_target", StartLine: 10, EndLine: 10, Body: "Fix this", CreatedAt: "2025-01-01T00:00:00Z", UpdatedAt: "2025-01-01T00:00:00Z"},
				},
			},
		},
	}
	targetData, _ := json.MarshalIndent(targetCJ, "", "  ")
	os.WriteFile(filepath.Join(reviewDir, "correct.json"), targetData, 0644)

	localDir := t.TempDir()
	localCJ := HunkyardJSON{Branch: "other", ReviewRound: 1, Files: map[string]session.HunkyardJSONFile{}}
	localData, _ := json.MarshalIndent(localCJ, "", "  ")
	os.WriteFile(session.MustMkdirAll(filepath.Join(reviewFolder(t, localDir), "review.json")), localData, 0644)

	err := addReplyToHunkyardJSONAtPathWithRedirect("c_target", "Done, fixed", "", false, reviewFolder(t, localDir), "", true)
	if err != nil {
		t.Fatalf("expected fallback to find comment, got error: %v", err)
	}

	data, _ := os.ReadFile(filepath.Join(reviewDir, "correct.json", "review.json"))
	var result HunkyardJSON
	json.Unmarshal(data, &result)
	comments := result.Files["main.go"].Comments
	if len(comments[0].Replies) != 1 {
		t.Fatalf("expected 1 reply in fallback file, got %d", len(comments[0].Replies))
	}
	if comments[0].Replies[0].Body != "Done, fixed" {
		t.Errorf("reply body = %q", comments[0].Replies[0].Body)
	}

	localData2, _ := os.ReadFile(filepath.Join(reviewFolder(t, localDir), "review.json"))
	var localResult HunkyardJSON
	json.Unmarshal(localData2, &localResult)
	if len(localResult.Files) != 0 {
		t.Error("local review file should not have been modified")
	}
}

func readHunkyardJSON(t *testing.T, dir string) HunkyardJSON {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(reviewFolder(t, dir), "review.json"))
	if err != nil {
		t.Fatalf("reading review.json: %v", err)
	}
	var cj HunkyardJSON
	if err := json.Unmarshal(data, &cj); err != nil {
		t.Fatalf("parsing .hunkyard.json: %v", err)
	}
	return cj
}

func TestBulkAddCommentsToHunkyardJSON_MixedCommentsAndReplies(t *testing.T) {
	dir := testutil.InitTestRepo(t)
	t.Chdir(dir)

	testutil.WriteFile(t, filepath.Join(dir, "main.go"), "package main\n\nfunc main() {\n\tfmt.Println(\"hello\")\n}\n")

	entries := []BulkCommentEntry{
		{File: "main.go", Line: 1, Body: "Add package doc"},
		{File: "main.go", Line: 3, EndLine: 4, Body: "Extract to function"},
	}

	err := bulkAddCommentsToHunkyardJSONAtPathWithRedirect(entries, "TestBot", reviewFolder(t, dir), session.InheritedScope{}, true)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	cj := readHunkyardJSON(t, dir)
	cf, ok := cj.Files["main.go"]
	if !ok {
		t.Fatal("main.go not in .hunkyard.json")
	}
	if len(cf.Comments) != 2 {
		t.Fatalf("expected 2 comments, got %d", len(cf.Comments))
	}
	if cf.Comments[0].StartLine != 1 || cf.Comments[0].EndLine != 1 {
		t.Errorf("c1: expected line 1, got %d-%d", cf.Comments[0].StartLine, cf.Comments[0].EndLine)
	}
	if cf.Comments[1].StartLine != 3 || cf.Comments[1].EndLine != 4 {
		t.Errorf("c2: expected lines 3-4, got %d-%d", cf.Comments[1].StartLine, cf.Comments[1].EndLine)
	}
	if cf.Comments[0].Author != "TestBot" {
		t.Errorf("expected author TestBot, got %q", cf.Comments[0].Author)
	}

	firstCommentID := cf.Comments[0].ID
	replyEntries := []BulkCommentEntry{
		{ReplyTo: firstCommentID, Body: "Done — added godoc comment", Resolve: true},
	}
	err = bulkAddCommentsToHunkyardJSONAtPathWithRedirect(replyEntries, "TestBot", reviewFolder(t, dir), session.InheritedScope{}, true)
	if err != nil {
		t.Fatalf("unexpected error on reply: %v", err)
	}

	cj = readHunkyardJSON(t, dir)
	cf = cj.Files["main.go"]
	if len(cf.Comments[0].Replies) != 1 {
		t.Fatalf("expected 1 reply on c1, got %d", len(cf.Comments[0].Replies))
	}
	if !cf.Comments[0].Resolved {
		t.Error("c1 should be resolved")
	}
}

func TestBulkAddCommentsToHunkyardJSON_EmptyBody(t *testing.T) {
	dir := testutil.InitTestRepo(t)
	entries := []BulkCommentEntry{{File: "main.go", Line: 1, Body: ""}}
	err := bulkAddCommentsToHunkyardJSONAtPathWithRedirect(entries, "Bot", reviewFolder(t, dir), session.InheritedScope{}, true)
	if err == nil || !strings.Contains(err.Error(), "body is required") {
		t.Errorf("expected body required error, got: %v", err)
	}
}

func TestBulkAddCommentsToHunkyardJSON_MissingFile(t *testing.T) {
	dir := testutil.InitTestRepo(t)
	entries := []BulkCommentEntry{{Line: 1, Body: "test"}}
	err := bulkAddCommentsToHunkyardJSONAtPathWithRedirect(entries, "Bot", reviewFolder(t, dir), session.InheritedScope{}, true)
	if err == nil || !strings.Contains(err.Error(), "file is required") {
		t.Errorf("expected file required error, got: %v", err)
	}
}

func TestBulkAddCommentsToHunkyardJSON_InvalidLine(t *testing.T) {
	dir := testutil.InitTestRepo(t)
	entries := []BulkCommentEntry{{File: "main.go", Line: 0, Body: "test"}}
	err := bulkAddCommentsToHunkyardJSONAtPathWithRedirect(entries, "Bot", reviewFolder(t, dir), session.InheritedScope{}, true)
	if err == nil || !strings.Contains(err.Error(), "line must be > 0") {
		t.Errorf("expected line error, got: %v", err)
	}
}

func TestBulkAddCommentsToHunkyardJSON_PathTraversal(t *testing.T) {
	dir := testutil.InitTestRepo(t)
	entries := []BulkCommentEntry{{File: "../etc/passwd", Line: 1, Body: "test"}}
	err := bulkAddCommentsToHunkyardJSONAtPathWithRedirect(entries, "Bot", reviewFolder(t, dir), session.InheritedScope{}, true)
	if err == nil || !strings.Contains(err.Error(), "must be relative") {
		t.Errorf("expected path traversal error, got: %v", err)
	}
}

func TestBulkAddCommentsToHunkyardJSON_EmptyEntries(t *testing.T) {
	dir := testutil.InitTestRepo(t)
	err := bulkAddCommentsToHunkyardJSONAtPathWithRedirect(nil, "Bot", reviewFolder(t, dir), session.InheritedScope{}, true)
	if err == nil || !strings.Contains(err.Error(), "no comment entries") {
		t.Errorf("expected empty entries error, got: %v", err)
	}
}

func TestBulkAddCommentsToHunkyardJSON_ReplyNotFound(t *testing.T) {
	dir := testutil.InitTestRepo(t)
	testutil.SetHome(t, t.TempDir())
	entries := []BulkCommentEntry{{ReplyTo: "c99", Body: "reply"}}
	err := bulkAddCommentsToHunkyardJSONAtPathWithRedirect(entries, "Bot", reviewFolder(t, dir), session.InheritedScope{}, true)
	if err == nil || !strings.Contains(err.Error(), "not found") {
		t.Errorf("expected not found error, got: %v", err)
	}
}

func writeAltReviewFile(t *testing.T, name string, cj HunkyardJSON) string {
	t.Helper()
	home, _ := os.UserHomeDir()
	dir := filepath.Join(home, ".hunkyard", "reviews")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name+".json")
	data, _ := json.MarshalIndent(cj, "", "  ")
	if err := os.WriteFile(path, data, 0644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestBulkAddCommentsToHunkyardJSON_RedirectsRepliesToAltFile(t *testing.T) {
	dir := testutil.InitTestRepo(t)
	testutil.SetHome(t, t.TempDir())

	altPath := writeAltReviewFile(t, "alt_review", HunkyardJSON{
		Files: map[string]session.HunkyardJSONFile{
			"spec.md": {Comments: []Comment{{ID: "c_spec1", StartLine: 1, EndLine: 1, Body: "original"}}},
		},
	})

	entries := []BulkCommentEntry{
		{ReplyTo: "c_spec1", Body: "addressed"},
		{Body: "general note on the spec"},
	}
	err := bulkAddCommentsToHunkyardJSONAtPathWithRedirect(entries, "Bot", reviewFolder(t, dir), session.InheritedScope{}, true)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	primaryPath := filepath.Join(dir, ".hunkyard")
	if data, err := os.ReadFile(primaryPath); err == nil {
		var cj HunkyardJSON
		json.Unmarshal(data, &cj)
		for _, cf := range cj.Files {
			if len(cf.Comments) > 0 {
				t.Errorf("primary file should not have been modified, found %d comments", len(cf.Comments))
			}
		}
		if len(cj.ReviewComments) > 0 {
			t.Errorf("primary file should not have review comments, got %d", len(cj.ReviewComments))
		}
	}

	altData, err := os.ReadFile(review.ReviewPathsFor(altPath).Review)
	if err != nil {
		t.Fatal(err)
	}
	var alt HunkyardJSON
	if err := json.Unmarshal(altData, &alt); err != nil {
		t.Fatal(err)
	}
	cf := alt.Files["spec.md"]
	if len(cf.Comments) != 1 || len(cf.Comments[0].Replies) != 1 {
		t.Fatalf("expected 1 reply on c_spec1, got comments=%d replies=%d",
			len(cf.Comments), len(cf.Comments[0].Replies))
	}
	if cf.Comments[0].Replies[0].Body != "addressed" {
		t.Errorf("reply body = %q", cf.Comments[0].Replies[0].Body)
	}
	if len(alt.ReviewComments) != 1 || alt.ReviewComments[0].Body != "general note on the spec" {
		t.Errorf("expected new review comment in alt file, got %+v", alt.ReviewComments)
	}
}

func TestBulkAddCommentsToHunkyardJSON_RejectsSplitTargets(t *testing.T) {
	dir := testutil.InitTestRepo(t)
	testutil.SetHome(t, t.TempDir())

	testutil.WriteFile(t, filepath.Join(dir, "main.go"), "package main\n")
	if err := bulkAddCommentsToHunkyardJSONAtPathWithRedirect(
		[]BulkCommentEntry{{File: "main.go", Line: 1, Body: "primary comment"}},
		"Bot", reviewFolder(t, dir), session.InheritedScope{}, true); err != nil {
		t.Fatal(err)
	}
	primaryCJ := readHunkyardJSON(t, dir)
	primaryCommentID := primaryCJ.Files["main.go"].Comments[0].ID

	writeAltReviewFile(t, "alt_review", HunkyardJSON{
		Files: map[string]session.HunkyardJSONFile{
			"spec.md": {Comments: []Comment{{ID: "c_alt1", StartLine: 1, EndLine: 1, Body: "alt"}}},
		},
	})

	entries := []BulkCommentEntry{
		{ReplyTo: primaryCommentID, Body: "reply to primary"},
		{ReplyTo: "c_alt1", Body: "reply to alt"},
	}
	err := bulkAddCommentsToHunkyardJSONAtPathWithRedirect(entries, "Bot", reviewFolder(t, dir), session.InheritedScope{}, true)
	if err == nil {
		t.Fatal("expected split-target error, got nil")
	}
	if !strings.Contains(err.Error(), "multiple review files") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestBulkAddCommentsToHunkyardJSON_RejectsRepliesAcrossTwoAltFiles(t *testing.T) {
	dir := testutil.InitTestRepo(t)
	testutil.SetHome(t, t.TempDir())

	writeAltReviewFile(t, "alt_one", HunkyardJSON{
		Files: map[string]session.HunkyardJSONFile{
			"a.md": {Comments: []Comment{{ID: "c_one", StartLine: 1, EndLine: 1, Body: "a"}}},
		},
	})
	writeAltReviewFile(t, "alt_two", HunkyardJSON{
		Files: map[string]session.HunkyardJSONFile{
			"b.md": {Comments: []Comment{{ID: "c_two", StartLine: 1, EndLine: 1, Body: "b"}}},
		},
	})

	entries := []BulkCommentEntry{
		{ReplyTo: "c_one", Body: "x"},
		{ReplyTo: "c_two", Body: "y"},
	}
	err := bulkAddCommentsToHunkyardJSONAtPathWithRedirect(entries, "Bot", reviewFolder(t, dir), session.InheritedScope{}, true)
	if err == nil || !strings.Contains(err.Error(), "multiple review files") {
		t.Fatalf("expected multi-file error, got: %v", err)
	}
}

func TestBulkAddCommentsToHunkyardJSON_PerEntryAuthor(t *testing.T) {
	dir := testutil.InitTestRepo(t)
	t.Chdir(dir)
	testutil.WriteFile(t, filepath.Join(dir, "main.go"), "package main\n")
	entries := []BulkCommentEntry{
		{File: "main.go", Line: 1, Body: "from global author"},
		{File: "main.go", Line: 1, Body: "from custom author", Author: "CustomBot"},
	}
	err := bulkAddCommentsToHunkyardJSONAtPathWithRedirect(entries, "GlobalBot", reviewFolder(t, dir), session.InheritedScope{}, true)
	if err != nil {
		t.Fatal(err)
	}
	cj := readHunkyardJSON(t, dir)
	if cj.Files["main.go"].Comments[0].Author != "GlobalBot" {
		t.Errorf("expected GlobalBot, got %q", cj.Files["main.go"].Comments[0].Author)
	}
	if cj.Files["main.go"].Comments[1].Author != "CustomBot" {
		t.Errorf("expected CustomBot, got %q", cj.Files["main.go"].Comments[1].Author)
	}
}

func TestBulkAddCommentsToHunkyardJSON_MultipleFiles(t *testing.T) {
	dir := testutil.InitTestRepo(t)
	t.Chdir(dir)
	testutil.WriteFile(t, filepath.Join(dir, "a.go"), "package a\n")
	testutil.WriteFile(t, filepath.Join(dir, "b.go"), "package b\n")
	entries := []BulkCommentEntry{
		{File: "a.go", Line: 1, Body: "comment on a"},
		{File: "b.go", Line: 1, Body: "comment on b"},
	}
	err := bulkAddCommentsToHunkyardJSONAtPathWithRedirect(entries, "Bot", reviewFolder(t, dir), session.InheritedScope{}, true)
	if err != nil {
		t.Fatal(err)
	}
	cj := readHunkyardJSON(t, dir)
	if len(cj.Files["a.go"].Comments) != 1 {
		t.Errorf("expected 1 comment on a.go, got %d", len(cj.Files["a.go"].Comments))
	}
	if len(cj.Files["b.go"].Comments) != 1 {
		t.Errorf("expected 1 comment on b.go, got %d", len(cj.Files["b.go"].Comments))
	}
}

func TestBulkAddCommentsToHunkyardJSON_EndLineDefaultsToLine(t *testing.T) {
	dir := testutil.InitTestRepo(t)
	t.Chdir(dir)
	testutil.WriteFile(t, filepath.Join(dir, "main.go"), "package main\nline2\nline3\nline4\nline5\n")
	entries := []BulkCommentEntry{
		{File: "main.go", Line: 2, Body: "single line - no end_line"},
		{File: "main.go", Line: 3, EndLine: 5, Body: "explicit range"},
	}
	err := bulkAddCommentsToHunkyardJSONAtPathWithRedirect(entries, "Bot", reviewFolder(t, dir), session.InheritedScope{}, true)
	if err != nil {
		t.Fatal(err)
	}
	cj := readHunkyardJSON(t, dir)
	cf := cj.Files["main.go"]
	if cf.Comments[0].StartLine != 2 || cf.Comments[0].EndLine != 2 {
		t.Errorf("expected line 2-2, got %d-%d", cf.Comments[0].StartLine, cf.Comments[0].EndLine)
	}
	if cf.Comments[1].StartLine != 3 || cf.Comments[1].EndLine != 5 {
		t.Errorf("expected lines 3-5, got %d-%d", cf.Comments[1].StartLine, cf.Comments[1].EndLine)
	}
}

func TestParseLineSpec(t *testing.T) {
	tests := []struct {
		spec      string
		wantStart int
		wantEnd   int
		wantErr   bool
	}{
		{"5", 5, 5, false},
		{"10-20", 10, 20, false},
		{"1-1", 1, 1, false},
		{"abc", 0, 0, true},
		{"1-abc", 0, 0, true},
		{"abc-5", 0, 0, true},
	}
	for _, tc := range tests {
		start, end, err := parseLineSpec(tc.spec)
		if tc.wantErr {
			if err == nil {
				t.Errorf("parseLineSpec(%q): expected error", tc.spec)
			}
			continue
		}
		if err != nil {
			t.Errorf("parseLineSpec(%q): unexpected error: %v", tc.spec, err)
			continue
		}
		if start != tc.wantStart || end != tc.wantEnd {
			t.Errorf("parseLineSpec(%q) = %d,%d; want %d,%d", tc.spec, start, end, tc.wantStart, tc.wantEnd)
		}
	}
}

func TestBulkCommentEntry_UnmarshalJSON_IntLine(t *testing.T) {
	data := `{"file": "main.go", "line": 42, "body": "fix"}`
	var e BulkCommentEntry
	if err := json.Unmarshal([]byte(data), &e); err != nil {
		t.Fatal(err)
	}
	if e.Line != 42 {
		t.Errorf("Line = %d, want 42", e.Line)
	}
	if e.LineSpec != "" {
		t.Errorf("LineSpec = %q, want empty", e.LineSpec)
	}
}

func TestBulkCommentEntry_UnmarshalJSON_StringLine(t *testing.T) {
	data := `{"file": "main.go", "line": "10-20", "body": "fix"}`
	var e BulkCommentEntry
	if err := json.Unmarshal([]byte(data), &e); err != nil {
		t.Fatal(err)
	}
	if e.LineSpec != "10-20" {
		t.Errorf("LineSpec = %q, want 10-20", e.LineSpec)
	}
	if e.Line != 0 {
		t.Errorf("Line = %d, want 0", e.Line)
	}
}

func TestBulkCommentEntry_UnmarshalJSON_NoLine(t *testing.T) {
	data := `{"file": "main.go", "body": "file-level note", "scope": "file"}`
	var e BulkCommentEntry
	if err := json.Unmarshal([]byte(data), &e); err != nil {
		t.Fatal(err)
	}
	if e.Line != 0 {
		t.Errorf("Line = %d, want 0", e.Line)
	}
	if e.LineSpec != "" {
		t.Errorf("LineSpec = %q, want empty", e.LineSpec)
	}
	if e.Scope != "file" {
		t.Errorf("Scope = %q, want file", e.Scope)
	}
}

func TestBulkCommentEntry_UnmarshalJSON_InvalidLineType(t *testing.T) {
	data := `{"file": "main.go", "line": true, "body": "fix"}`
	var e BulkCommentEntry
	err := json.Unmarshal([]byte(data), &e)
	if err == nil {
		t.Fatal("expected error for non-int/non-string line, got nil")
	}
	if !strings.Contains(err.Error(), "line must be int or string") {
		t.Errorf("unexpected error message: %v", err)
	}
}

func TestAppendReply_ToReviewComment(t *testing.T) {
	cj := &HunkyardJSON{
		ReviewComments: []Comment{
			{ID: "r0", Body: "general note", Scope: "review"},
		},
		Files: make(map[string]session.HunkyardJSONFile),
	}

	err := appendReply(cj, "r0", "done, addressed", "", false, "")
	if err != nil {
		t.Fatalf("appendReply to review comment: %v", err)
	}
	if len(cj.ReviewComments[0].Replies) != 1 {
		t.Fatalf("expected 1 reply, got %d", len(cj.ReviewComments[0].Replies))
	}
	if cj.ReviewComments[0].Replies[0].Body != "done, addressed" {
		t.Errorf("reply body = %q", cj.ReviewComments[0].Replies[0].Body)
	}
}

func TestAppendReply_ToReviewCommentWithResolve(t *testing.T) {
	cj := &HunkyardJSON{
		ReviewComments: []Comment{
			{ID: "r0", Body: "needs fixing", Scope: "review"},
		},
		Files: make(map[string]session.HunkyardJSONFile),
	}

	err := appendReply(cj, "r0", "fixed", "agent", true, "")
	if err != nil {
		t.Fatalf("appendReply: %v", err)
	}
	if !cj.ReviewComments[0].Resolved {
		t.Error("expected review comment to be resolved after reply with resolve=true")
	}
}

func TestAppendReply_NotFound(t *testing.T) {
	cj := &HunkyardJSON{
		Files: make(map[string]session.HunkyardJSONFile),
	}
	err := appendReply(cj, "c99", "reply", "agent", false, "")
	if err == nil {
		t.Fatal("expected error for nonexistent comment")
	}
}

func TestAppendReviewComment(t *testing.T) {
	cj := &HunkyardJSON{Files: make(map[string]session.HunkyardJSONFile)}

	appendReviewCommentScoped(cj, "general observation", "reviewer", session.InheritedScope{})

	if len(cj.ReviewComments) != 1 {
		t.Fatalf("expected 1 review comment, got %d", len(cj.ReviewComments))
	}
	if cj.ReviewComments[0].Body != "general observation" {
		t.Errorf("body = %q", cj.ReviewComments[0].Body)
	}
	if cj.ReviewComments[0].Author != "reviewer" {
		t.Errorf("author = %q", cj.ReviewComments[0].Author)
	}
	if cj.ReviewComments[0].Scope != "review" {
		t.Errorf("scope = %q, want review", cj.ReviewComments[0].Scope)
	}
	if !strings.HasPrefix(cj.ReviewComments[0].ID, "r_") || len(cj.ReviewComments[0].ID) != 8 {
		t.Errorf("ID = %q, want r_ prefix + 6 hex chars", cj.ReviewComments[0].ID)
	}

	appendReviewCommentScoped(cj, "second note", "reviewer", session.InheritedScope{})
	if !strings.HasPrefix(cj.ReviewComments[1].ID, "r_") || len(cj.ReviewComments[1].ID) != 8 {
		t.Errorf("second ID = %q, want r_ prefix + 6 hex chars", cj.ReviewComments[1].ID)
	}
	if cj.ReviewComments[0].ID == cj.ReviewComments[1].ID {
		t.Errorf("review comment IDs should be unique, both = %q", cj.ReviewComments[0].ID)
	}
}

func TestAppendFileComment(t *testing.T) {
	cj := &HunkyardJSON{Files: make(map[string]session.HunkyardJSONFile)}

	appendFileCommentScoped(cj, "server.go", "needs restructuring", "reviewer", session.InheritedScope{})

	cf, ok := cj.Files["server.go"]
	if !ok {
		t.Fatal("expected server.go in files")
	}
	if len(cf.Comments) != 1 {
		t.Fatalf("expected 1 comment, got %d", len(cf.Comments))
	}
	if cf.Comments[0].Scope != "file" {
		t.Errorf("scope = %q, want file", cf.Comments[0].Scope)
	}
	if cf.Comments[0].StartLine != 0 || cf.Comments[0].EndLine != 0 {
		t.Errorf("expected zero lines for file-level comment, got %d-%d", cf.Comments[0].StartLine, cf.Comments[0].EndLine)
	}
}

func TestAppendComment_IDIncrementsGlobally(t *testing.T) {
	cj := &HunkyardJSON{Files: make(map[string]session.HunkyardJSONFile)}

	appendCommentScoped(cj, "main.go", 1, 1, "first", "reviewer", session.InheritedScope{})
	appendCommentScoped(cj, "server.go", 5, 5, "second", "reviewer", session.InheritedScope{})

	c1 := cj.Files["main.go"].Comments[0]
	c2 := cj.Files["server.go"].Comments[0]

	if c1.ID == c2.ID {
		t.Errorf("comment IDs should be unique across files: both = %q", c1.ID)
	}
}

func TestAddCommentToHunkyardJSON_RoundTrip(t *testing.T) {
	dir := testutil.InitTestRepo(t)
	t.Chdir(dir)

	err := addCommentToHunkyardJSONAtPath("README.md", 1, 1, "fix typo", "reviewer", reviewFolder(t, dir), session.InheritedScope{})
	if err != nil {
		t.Fatalf("addCommentToHunkyardJSON: %v", err)
	}

	hunkyardPath := reviewFolder(t, dir)
	data, err := os.ReadFile(review.ReviewPathsFor(hunkyardPath).Review)
	if err != nil {
		t.Fatalf("reading .hunkyard.json: %v", err)
	}
	var cj HunkyardJSON
	if err := json.Unmarshal(data, &cj); err != nil {
		t.Fatalf("parsing .hunkyard.json: %v", err)
	}
	cf, ok := cj.Files["README.md"]
	if !ok {
		t.Fatal("expected README.md in .hunkyard.json files")
	}
	if len(cf.Comments) != 1 {
		t.Fatalf("expected 1 comment, got %d", len(cf.Comments))
	}
	if cf.Comments[0].Body != "fix typo" {
		t.Errorf("body = %q, want fix typo", cf.Comments[0].Body)
	}
	if cf.Comments[0].Author != "reviewer" {
		t.Errorf("author = %q, want reviewer", cf.Comments[0].Author)
	}

	err = addCommentToHunkyardJSONAtPath("README.md", 3, 5, "refactor this section", "agent", reviewFolder(t, dir), session.InheritedScope{})
	if err != nil {
		t.Fatalf("second addCommentToHunkyardJSON: %v", err)
	}

	data, _ = os.ReadFile(review.ReviewPathsFor(hunkyardPath).Review)
	json.Unmarshal(data, &cj)
	if len(cj.Files["README.md"].Comments) != 2 {
		t.Errorf("expected 2 comments after second add, got %d", len(cj.Files["README.md"].Comments))
	}
}

func TestAddReplyToHunkyardJSON_RoundTrip(t *testing.T) {
	dir := testutil.InitTestRepo(t)
	t.Chdir(dir)

	err := addCommentToHunkyardJSONAtPath("README.md", 1, 1, "fix this", "reviewer", reviewFolder(t, dir), session.InheritedScope{})
	if err != nil {
		t.Fatal(err)
	}

	hunkyardPath := reviewFolder(t, dir)
	data, _ := os.ReadFile(review.ReviewPathsFor(hunkyardPath).Review)
	var cj HunkyardJSON
	json.Unmarshal(data, &cj)
	commentID := cj.Files["README.md"].Comments[0].ID

	err = addReplyToHunkyardJSONAtPathWithRedirect(commentID, "done, fixed", "", false, reviewFolder(t, dir), "", true)
	if err != nil {
		t.Fatalf("addReplyToHunkyardJSON: %v", err)
	}

	data, _ = os.ReadFile(review.ReviewPathsFor(hunkyardPath).Review)
	json.Unmarshal(data, &cj)
	if len(cj.Files["README.md"].Comments[0].Replies) != 1 {
		t.Fatalf("expected 1 reply, got %d", len(cj.Files["README.md"].Comments[0].Replies))
	}
	if cj.Files["README.md"].Comments[0].Replies[0].Body != "done, fixed" {
		t.Errorf("reply body = %q", cj.Files["README.md"].Comments[0].Replies[0].Body)
	}
}

func TestAddReplyToHunkyardJSON_WithResolve_ViaFile(t *testing.T) {
	dir := testutil.InitTestRepo(t)
	t.Chdir(dir)

	addCommentToHunkyardJSONAtPath("README.md", 1, 1, "fix this", "reviewer", reviewFolder(t, dir), session.InheritedScope{})

	hunkyardPath := reviewFolder(t, dir)
	data, _ := os.ReadFile(review.ReviewPathsFor(hunkyardPath).Review)
	var cj HunkyardJSON
	json.Unmarshal(data, &cj)
	commentID := cj.Files["README.md"].Comments[0].ID

	err := addReplyToHunkyardJSONAtPathWithRedirect(commentID, "done", "agent", true, reviewFolder(t, dir), "", true)
	if err != nil {
		t.Fatal(err)
	}

	data, _ = os.ReadFile(review.ReviewPathsFor(hunkyardPath).Review)
	json.Unmarshal(data, &cj)
	if !cj.Files["README.md"].Comments[0].Resolved {
		t.Error("expected comment to be resolved after reply with resolve=true")
	}
}

func TestAddFileCommentToHunkyardJSON_RejectsAbsolutePath(t *testing.T) {
	dir := testutil.InitTestRepo(t)
	t.Chdir(dir)

	err := addFileCommentToHunkyardJSONAtPath("/etc/passwd", "test", "author", reviewFolder(t, ""), session.InheritedScope{})
	if err == nil {
		t.Fatal("expected error for absolute path")
	}
}

func TestAddFileCommentToHunkyardJSON_RejectsTraversal(t *testing.T) {
	dir := testutil.InitTestRepo(t)
	t.Chdir(dir)

	err := addFileCommentToHunkyardJSONAtPath("../outside", "test", "author", reviewFolder(t, ""), session.InheritedScope{})
	if err == nil {
		t.Fatal("expected error for path traversal")
	}
}

func TestAddReviewCommentToHunkyardJSON_RoundTrip(t *testing.T) {
	dir := testutil.InitTestRepo(t)
	t.Chdir(dir)

	err := addReviewCommentToHunkyardJSONAtPath("overall the code is good", "reviewer", reviewFolder(t, dir), session.InheritedScope{})
	if err != nil {
		t.Fatalf("addReviewCommentToHunkyardJSON: %v", err)
	}

	hunkyardPath := reviewFolder(t, dir)
	data, err := os.ReadFile(review.ReviewPathsFor(hunkyardPath).Review)
	if err != nil {
		t.Fatal(err)
	}
	var cj HunkyardJSON
	json.Unmarshal(data, &cj)
	if len(cj.ReviewComments) != 1 {
		t.Fatalf("expected 1 review comment, got %d", len(cj.ReviewComments))
	}
	if cj.ReviewComments[0].Body != "overall the code is good" {
		t.Errorf("body = %q", cj.ReviewComments[0].Body)
	}
}

func TestAddReplyToHunkyardJSON_RandomIDs(t *testing.T) {
	dir := t.TempDir()

	cj := HunkyardJSON{
		Branch:      "feature",
		ReviewRound: 1,
		ReviewComments: []Comment{
			{ID: "r_aabb01", Body: "general architecture note", Scope: "review",
				CreatedAt: "2026-01-01T00:00:00Z", UpdatedAt: "2026-01-01T00:00:00Z"},
		},
		Files: map[string]session.HunkyardJSONFile{
			"src/main.go": {
				Status: "modified",
				Comments: []Comment{
					{ID: "c_a3f8b2", StartLine: 10, EndLine: 12, Body: "Extract this",
						CreatedAt: "2026-01-01T00:00:00Z", UpdatedAt: "2026-01-01T00:00:00Z"},
				},
			},
			"src/util.go": {
				Status: "modified",
				Comments: []Comment{
					{ID: "c_d4e5f6", StartLine: 5, EndLine: 5, Body: "Rename this",
						CreatedAt: "2026-01-01T00:00:00Z", UpdatedAt: "2026-01-01T00:00:00Z"},
				},
			},
		},
	}
	data, _ := json.MarshalIndent(cj, "", "  ")
	os.WriteFile(session.MustMkdirAll(filepath.Join(reviewFolder(t, dir), "review.json")), data, 0644)

	t.Run("reply to file comment by random ID", func(t *testing.T) {
		err := addReplyToHunkyardJSONAtPathWithRedirect("c_a3f8b2", "Done, extracted", "", false, reviewFolder(t, dir), "", true)
		if err != nil {
			t.Fatal(err)
		}

		data, _ := os.ReadFile(filepath.Join(reviewFolder(t, dir), "review.json"))
		var result HunkyardJSON
		json.Unmarshal(data, &result)

		replies := result.Files["src/main.go"].Comments[0].Replies
		if len(replies) != 1 {
			t.Fatalf("expected 1 reply, got %d", len(replies))
		}
		if replies[0].Body != "Done, extracted" {
			t.Errorf("reply body = %q", replies[0].Body)
		}
		if !strings.HasPrefix(replies[0].ID, "rp_") || len(replies[0].ID) != 9 {
			t.Errorf("reply ID = %q, want rp_ prefix + 6 hex chars", replies[0].ID)
		}
	})

	t.Run("reply to review comment by random ID", func(t *testing.T) {
		err := addReplyToHunkyardJSONAtPathWithRedirect("r_aabb01", "Acknowledged", "agent", false, reviewFolder(t, dir), "", true)
		if err != nil {
			t.Fatal(err)
		}

		data, _ := os.ReadFile(filepath.Join(reviewFolder(t, dir), "review.json"))
		var result HunkyardJSON
		json.Unmarshal(data, &result)

		replies := result.ReviewComments[0].Replies
		if len(replies) != 1 {
			t.Fatalf("expected 1 reply, got %d", len(replies))
		}
		if replies[0].Body != "Acknowledged" {
			t.Errorf("reply body = %q", replies[0].Body)
		}
		if !strings.HasPrefix(replies[0].ID, "rp_") {
			t.Errorf("reply ID = %q, want rp_ prefix", replies[0].ID)
		}
	})

	t.Run("review comment reply does not need path disambiguation", func(t *testing.T) {
		err := addReplyToHunkyardJSONAtPathWithRedirect("r_aabb01", "No path needed", "agent", true, reviewFolder(t, dir), "", true)
		if err != nil {
			t.Fatal(err)
		}

		data, _ := os.ReadFile(filepath.Join(reviewFolder(t, dir), "review.json"))
		var result HunkyardJSON
		json.Unmarshal(data, &result)

		if !result.ReviewComments[0].Resolved {
			t.Error("review comment should be resolved")
		}
		if len(result.ReviewComments[0].Replies) != 2 {
			t.Fatalf("expected 2 replies, got %d", len(result.ReviewComments[0].Replies))
		}
	})
}

func TestAppendReply_AmbiguousID(t *testing.T) {
	duplicateID := "c_abcdef"
	cj := &HunkyardJSON{
		Files: map[string]session.HunkyardJSONFile{
			"a.go": {
				Status: "modified",
				Comments: []Comment{
					{ID: duplicateID, StartLine: 1, EndLine: 1, Body: "fix"},
				},
			},
			"b.go": {
				Status: "modified",
				Comments: []Comment{
					{ID: duplicateID, StartLine: 5, EndLine: 5, Body: "fix"},
				},
			},
		},
	}

	t.Run("error without filterPath", func(t *testing.T) {
		err := appendReply(cj, duplicateID, "done", "agent", false, "")
		if err == nil {
			t.Fatal("expected disambiguation error")
		}
		if !strings.Contains(err.Error(), "use --path <file> to disambiguate") {
			t.Errorf("error = %q, want disambiguation message", err.Error())
		}
		if !strings.Contains(err.Error(), duplicateID) {
			t.Errorf("error should mention comment ID %q: %s", duplicateID, err.Error())
		}
	})

	t.Run("success with filterPath", func(t *testing.T) {
		cjClean := &HunkyardJSON{
			Files: map[string]session.HunkyardJSONFile{
				"a.go": {
					Status: "modified",
					Comments: []Comment{
						{ID: duplicateID, StartLine: 1, EndLine: 1, Body: "fix"},
					},
				},
				"b.go": {
					Status: "modified",
					Comments: []Comment{
						{ID: duplicateID, StartLine: 5, EndLine: 5, Body: "fix"},
					},
				},
			},
		}

		err := appendReply(cjClean, duplicateID, "done", "agent", false, "a.go")
		if err != nil {
			t.Fatalf("appendReply with filterPath: %v", err)
		}
		if len(cjClean.Files["a.go"].Comments[0].Replies) != 1 {
			t.Fatalf("expected 1 reply on a.go, got %d", len(cjClean.Files["a.go"].Comments[0].Replies))
		}
		if len(cjClean.Files["b.go"].Comments[0].Replies) != 0 {
			t.Error("b.go should have no replies when filterPath=a.go")
		}
	})

	t.Run("filterPath with wrong file", func(t *testing.T) {
		cjClean := &HunkyardJSON{
			Files: map[string]session.HunkyardJSONFile{
				"a.go": {
					Status:   "modified",
					Comments: []Comment{{ID: duplicateID, StartLine: 1, EndLine: 1, Body: "fix"}},
				},
			},
		}

		err := appendReply(cjClean, duplicateID, "done", "agent", false, "nonexistent.go")
		if err == nil {
			t.Fatal("expected not-found error with wrong filterPath")
		}
		if !strings.Contains(err.Error(), "not found") {
			t.Errorf("error = %q, want 'not found'", err.Error())
		}
	})
}

func TestAddCommentToHunkyardJSON_PopulatesAnchor(t *testing.T) {
	dir := testutil.InitTestRepo(t)
	t.Chdir(dir)

	testutil.WriteFile(t, filepath.Join(dir, "hello.go"), "package main\n\nfunc main() {\n\tfmt.Println(\"hello\")\n}\n")

	if err := addCommentToHunkyardJSONAtPath("hello.go", 3, 4, "Fix this function", "Bot", reviewFolder(t, dir), session.InheritedScope{}); err != nil {
		t.Fatalf("addCommentToHunkyardJSON: %v", err)
	}

	hunkyardPath, _ := review.ResolveReviewPath(dir)
	data, err := os.ReadFile(review.ReviewPathsFor(hunkyardPath).Review)
	if err != nil {
		t.Fatalf("read review file: %v", err)
	}

	var cj HunkyardJSON
	if err := json.Unmarshal(data, &cj); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	comments := cj.Files["hello.go"].Comments
	if len(comments) != 1 {
		t.Fatalf("expected 1 comment, got %d", len(comments))
	}

	want := "func main() {\n\tfmt.Println(\"hello\")"
	if comments[0].Anchor != want {
		t.Errorf("Anchor = %q, want %q", comments[0].Anchor, want)
	}
}

func TestBulkAddCommentsToHunkyardJSON_PopulatesAnchor(t *testing.T) {
	dir := testutil.InitTestRepo(t)
	t.Chdir(dir)

	testutil.WriteFile(t, filepath.Join(dir, "server.go"), "package main\n\nimport \"net/http\"\n\nfunc handler() {}\n")

	entries := []BulkCommentEntry{
		{File: "server.go", Line: 3, Body: "Why this import?"},
	}
	if err := bulkAddCommentsToHunkyardJSONAtPathWithRedirect(entries, "Bot", reviewFolder(t, dir), session.InheritedScope{}, true); err != nil {
		t.Fatalf("bulkAddCommentsToHunkyardJSON: %v", err)
	}

	hunkyardPath, _ := review.ResolveReviewPath(dir)
	data, err := os.ReadFile(review.ReviewPathsFor(hunkyardPath).Review)
	if err != nil {
		t.Fatalf("read review file: %v", err)
	}

	var cj HunkyardJSON
	if err := json.Unmarshal(data, &cj); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	comments := cj.Files["server.go"].Comments
	if len(comments) != 1 {
		t.Fatalf("expected 1 comment, got %d", len(comments))
	}

	if comments[0].Anchor != "import \"net/http\"" {
		t.Errorf("Anchor = %q, want %q", comments[0].Anchor, "import \"net/http\"")
	}
}

func TestProcessBulkReviewEntry_ReviewScope(t *testing.T) {
	cj := HunkyardJSON{Files: map[string]session.HunkyardJSONFile{}}
	e := BulkCommentEntry{Body: "overall looks good", Scope: "review"}
	err := processBulkReviewEntry(&cj, 0, e, "reviewer", session.InheritedScope{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(cj.ReviewComments) != 1 {
		t.Fatalf("expected 1 review comment, got %d", len(cj.ReviewComments))
	}
	if cj.ReviewComments[0].Body != "overall looks good" {
		t.Errorf("body = %q, want 'overall looks good'", cj.ReviewComments[0].Body)
	}
	if cj.ReviewComments[0].Author != "reviewer" {
		t.Errorf("author = %q, want 'reviewer'", cj.ReviewComments[0].Author)
	}
}

func TestProcessBulkReviewEntry_WithLineRejectsNoFile(t *testing.T) {
	cj := HunkyardJSON{Files: map[string]session.HunkyardJSONFile{}}
	e := BulkCommentEntry{Body: "bad", Scope: "review", Line: 5}
	err := processBulkReviewEntry(&cj, 0, e, "author", session.InheritedScope{})
	if err == nil {
		t.Error("expected error when review entry has line number")
	}
}

func TestProcessBulkReviewEntry_NonReviewScopeWithFile(t *testing.T) {
	cj := HunkyardJSON{Files: map[string]session.HunkyardJSONFile{}}
	e := BulkCommentEntry{Body: "bad", Scope: "line", File: "test.go"}
	err := processBulkReviewEntry(&cj, 1, e, "author", session.InheritedScope{})
	if err == nil {
		t.Error("expected error when non-review scope has file set")
	}
}

func TestProcessBulkReviewEntry_NoFileFallsThrough(t *testing.T) {
	cj := HunkyardJSON{Files: map[string]session.HunkyardJSONFile{}}
	e := BulkCommentEntry{Body: "general feedback", Scope: "line"}
	err := processBulkReviewEntry(&cj, 0, e, "author", session.InheritedScope{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(cj.ReviewComments) != 1 {
		t.Errorf("expected 1 review comment, got %d", len(cj.ReviewComments))
	}
}

func TestAddFileCommentToHunkyardJSON_Success(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteFile(t, filepath.Join(dir, "test.go"), "package main\n")

	cj := HunkyardJSON{
		Branch:  "main",
		BaseRef: "abc",
		Files:   map[string]session.HunkyardJSONFile{},
	}
	hunkyardPath := reviewFolder(t, dir)
	data, _ := json.Marshal(cj)
	os.WriteFile(session.MustMkdirAll(review.ReviewPathsFor(hunkyardPath).Review), data, 0644)

	err := addFileCommentToHunkyardJSONAtPath("test.go", "file-level feedback", "reviewer", reviewFolder(t, dir), session.InheritedScope{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	data, err = os.ReadFile(review.ReviewPathsFor(hunkyardPath).Review)
	if err != nil {
		t.Fatal(err)
	}
	var result HunkyardJSON
	json.Unmarshal(data, &result)

	cf, ok := result.Files["test.go"]
	if !ok {
		t.Fatal("expected test.go in files")
	}
	if len(cf.Comments) != 1 {
		t.Fatalf("expected 1 comment, got %d", len(cf.Comments))
	}
	if cf.Comments[0].Body != "file-level feedback" {
		t.Errorf("body = %q", cf.Comments[0].Body)
	}
	if cf.Comments[0].Scope != "file" {
		t.Errorf("scope = %q, want file", cf.Comments[0].Scope)
	}
}
