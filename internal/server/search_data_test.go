package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/BSH2409/hunkyard/internal/diff"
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

func TestSearchDataLimitsBatchSize(t *testing.T) {
	s, _ := newTestServer(t)
	response := httptest.NewRecorder()
	s.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/files/search-data?"+strings.Repeat("path=test.md&", 17), nil))
	if response.Code != http.StatusBadRequest {
		t.Fatalf("oversized batch: %d %s", response.Code, response.Body)
	}
}
