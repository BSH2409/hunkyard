package session

import (
	"os"
	"path/filepath"
	"testing"
)

func (s *Session) FileByPathForTest(path string) *FileEntry {
	return s.fileByPathLocked(path)
}

func (s *Session) SubscriberCountForTest() int {
	s.subMu.Lock()
	defer s.subMu.Unlock()
	return len(s.subscribers)
}

func (s *Session) FireOnLiveRoundStart(prev, next int) {
	if s.liveRoundStart != nil {
		s.liveRoundStart(prev, next)
	}
}

func (s *Session) InitTestChannels() {
	if s.subscribers == nil {
		s.subscribers = make(map[chan SSEEvent]struct{})
	}
	if s.roundComplete == nil {
		s.roundComplete = make(chan struct{}, 1)
	}
}

func NewTestSession(t *testing.T) *Session {
	t.Helper()
	dir := t.TempDir()
	mdPath := filepath.Join(dir, "plan.md")
	writeTestFile(t, mdPath, "# Plan\n\n## Step 1\n\nDo the thing\n")
	goPath := filepath.Join(dir, "main.go")
	writeTestFile(t, goPath, "package main\n\nfunc main() {}\n")

	s := &Session{
		RepoRoot:      dir,
		ReviewRound:   1,
		subscribers:   make(map[chan SSEEvent]struct{}),
		roundComplete: make(chan struct{}, 1),
		Files: []*FileEntry{
			{
				Path:     "plan.md",
				AbsPath:  mdPath,
				Status:   "added",
				FileType: "markdown",
				Content:  "# Plan\n\n## Step 1\n\nDo the thing\n",
				FileHash: "sha256:test1",
				Comments: []Comment{},
			},
			{
				Path:     "main.go",
				AbsPath:  goPath,
				Status:   "modified",
				FileType: "code",
				Content:  "package main\n\nfunc main() {}\n",
				FileHash: "sha256:test2",
				Comments: []Comment{},
			},
		},
	}
	// A comment arms a 200ms debounced write; let it finish (or cancel it)
	// before t.TempDir's cleanup, or it recreates the deleted folder.
	t.Cleanup(s.QuiesceForTest)
	return s
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := writeFileContent(path, content); err != nil {
		t.Fatal(err)
	}
}

func MustMkdirAll(path string) string {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		panic(err)
	}
	return path
}

func writeFileContent(path, content string) error {
	return os.WriteFile(path, []byte(content), 0o644)
}
