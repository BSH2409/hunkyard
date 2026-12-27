package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/BSH2409/hunkyard/internal/diff"
	"github.com/BSH2409/hunkyard/internal/session"
	"github.com/BSH2409/hunkyard/internal/testutil"
	"github.com/BSH2409/hunkyard/internal/vcs"
)

func TestSearchDataUsesPublishedComparison(t *testing.T) {
	s, sess := newTestServer(t)
	publishForTest(t, s)
	sess.Lock()
	sess.Files[0].Content = "edited line\n"
	sess.Unlock()

	response := httptest.NewRecorder()
	s.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/files/search-data?path=test.md&path=missing.md&since=published", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("search: %d %s", response.Code, response.Body)
	}
	var files map[string]struct {
		Content string
		Hunks   []diff.DiffHunk
	}
	if err := json.Unmarshal(response.Body.Bytes(), &files); err != nil {
		t.Fatal(err)
	}
	file := files["test.md"]
	if len(files) != 1 || file.Content != "edited line\n" || len(file.Hunks) != 1 || file.Hunks[0].NewCount != 1 {
		t.Fatalf("expected one file with its published comparison, got %+v", files)
	}
}

func TestSearchDataLoadsItsFilesWithOneDiff(t *testing.T) {
	testutil.SetHome(t, t.TempDir())
	dir := testutil.InitTestRepo(t)
	t.Chdir(dir)
	const files = 60
	name := func(i int) string { return fmt.Sprintf("file%02d.go", i) }
	for i := range files {
		testutil.WriteFile(t, filepath.Join(dir, name(i)), "package a\n")
	}
	testutil.Git(t, dir, "add", ".")
	testutil.Git(t, dir, "commit", "-m", "base")
	testutil.Git(t, dir, "checkout", "-b", "feature")
	for i := range files {
		testutil.WriteFile(t, filepath.Join(dir, name(i)), fmt.Sprintf("package a\n\nvar v%d int\n", i))
	}
	testutil.Git(t, dir, "commit", "-am", "change")
	sess, err := session.NewGitSession(&vcs.GitVCS{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	sess.ReviewDir = filepath.Join(t.TempDir(), "review")
	sess.InitTestChannels()
	t.Cleanup(sess.QuiesceForTest)
	s, err := NewServer(sess, frontendFS, "", "test", 0, "")
	if err != nil {
		t.Fatal(err)
	}

	query := url.Values{}
	for i := files - 16; i < files; i++ {
		query.Add("path", name(i))
	}
	trace := filepath.Join(t.TempDir(), "trace")
	t.Setenv("GIT_TRACE", trace)
	response := httptest.NewRecorder()
	s.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/files/search-data?"+query.Encode(), nil))
	log, err := os.ReadFile(trace)
	if err != nil {
		t.Fatal(err)
	}
	if started := strings.Count(string(log), "built-in: git diff"); started != 1 {
		t.Errorf("one search batch started git diff %d times", started)
	}

	var found map[string]struct {
		Content string
		Hunks   []diff.DiffHunk
	}
	if err := json.Unmarshal(response.Body.Bytes(), &found); err != nil {
		t.Fatal(err)
	}
	if len(found) != 16 {
		t.Fatalf("%d files, want 16", len(found))
	}
	for i := files - 16; i < files; i++ {
		file := found[name(i)]
		want, err := (&vcs.GitVCS{}).FileDiffUnified(name(i), sess.BaseRef, dir, false)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(file.Hunks, want) || !strings.Contains(file.Content, fmt.Sprintf("var v%d int", i)) {
			t.Errorf("%s = %+v, want the hunks of its own diff %+v", name(i), file, want)
		}
	}
}

func TestSearchDataLimitsBatchSize(t *testing.T) {
	s, _ := newTestServer(t)
	response := httptest.NewRecorder()
	s.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/files/search-data?"+strings.Repeat("path=test.md&", 17), nil))
	if response.Code != http.StatusBadRequest {
		t.Fatalf("oversized batch: %d %s", response.Code, response.Body)
	}
}
