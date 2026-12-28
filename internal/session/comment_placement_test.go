package session

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BSH2409/hunkyard/internal/vcs"
)

const commentedLine = 40

func numberedLines(prefix string, count int) string {
	var text strings.Builder
	for i := range count {
		fmt.Fprintf(&text, "%s %d %x\n", prefix, i+1, (i+1)*7919)
	}
	return text.String()
}

type placementReview struct {
	t    *testing.T
	s    *Session
	path string
	file string
	open func() *Session
}

func (r *placementReview) write(text string) { writeFile(r.t, r.file, text) }

func (r *placementReview) comment(line int) string {
	r.t.Helper()
	if _, ok := r.s.GetFileSnapshot(r.path); !ok {
		r.t.Fatal("the file cannot be opened")
	}
	c, ok := r.s.AddComment(r.path, line, line, "", "check this", "", "a")
	if !ok {
		r.t.Fatal("comment refused")
	}
	return c.ID
}

func (r *placementReview) refresh() {
	r.t.Helper()
	if err := r.s.RefreshWorkingTree(); err != nil {
		r.t.Fatal(err)
	}
}

func (r *placementReview) resume() {
	r.t.Helper()
	if err := r.s.SyncWriteFiles(); err != nil {
		r.t.Fatal(err)
	}
	r.s.QuiesceForTest()
	r.s = r.open()
}

func (r *placementReview) endRound() {
	r.t.Helper()
	if err := r.s.SignalRoundComplete(); err != nil {
		r.t.Fatal(err)
	}
	<-r.s.roundComplete
	if r.s.Mode == "git" {
		r.s.handleRoundCompleteGit()
	} else {
		r.s.handleRoundCompleteFiles()
	}
}

func (r *placementReview) expect(step, id string, line int, drifted bool) {
	r.t.Helper()
	for _, c := range r.s.GetComments(r.path) {
		if c.ID == id {
			if c.StartLine != line || c.EndLine != line || c.Drifted != drifted {
				r.t.Errorf("%s: comment on %d-%d, drifted %v; want %d, %v", step, c.StartLine, c.EndLine, c.Drifted, line, drifted)
			}
			return
		}
	}
	r.t.Errorf("%s: comment lost", step)
}

func newPlacementReview(t *testing.T, mode, path string, others int, text string) *placementReview {
	t.Helper()
	dir := initTestRepo(t)
	t.Chdir(dir)
	setHome(t, t.TempDir())
	gitT(t, dir, "checkout", "-b", "feature")
	r := &placementReview{t: t, path: path, file: filepath.Join(dir, path)}
	for i := range others {
		writeFile(t, filepath.Join(dir, fmt.Sprintf("a%02d.go", i)), "x\n")
	}
	r.write(text)
	reviewDir := filepath.Join(t.TempDir(), "review")
	r.open = func() *Session {
		var s *Session
		var err error
		if mode == "git" {
			s, err = NewGitSession(&vcs.GitVCS{}, nil)
		} else {
			s, err = NewSessionFromFiles([]string{r.file}, nil)
		}
		if err != nil {
			t.Fatal(err)
		}
		s.ReviewDir = reviewDir
		s.LoadHunkyardJSON()
		s.MarkSessionStarted()
		t.Cleanup(s.QuiesceForTest)
		return s
	}
	r.s = r.open()
	return r
}

func TestCommentsFollowTheirLines(t *testing.T) {
	text := numberedLines("line", 60)
	added := numberedLines("added", 10)
	lines := strings.SplitAfter(text, "\n")
	fixed := strings.Join(lines[:commentedLine-1], "") + "rewritten completely\n" + strings.Join(lines[commentedLine:], "")
	const moved = commentedLine + 10

	for _, review := range []struct {
		mode, path string
		others     int
	}{
		{"git", "code.go", 0},
		{"git", "z.go", lazyFileThreshold + 3},
		{"git", "plan.md", 0},
		{"files", "plan.md", 0},
	} {
		run := func(name string, steps func(r *placementReview, id string)) {
			t.Run(fmt.Sprintf("%s %s, %s", review.mode, review.path, name), func(t *testing.T) {
				r := newPlacementReview(t, review.mode, review.path, review.others, text)
				steps(r, r.comment(commentedLine))
			})
		}
		run("refresh", func(r *placementReview, id string) {
			r.write(added + text)
			r.refresh()
			r.expect("refresh", id, moved, false)
			r.endRound()
			r.expect("round without an edit", id, moved, false)
			r.write(added + added + text)
			r.endRound()
			r.expect("next round", id, moved+10, false)
		})
		run("refresh, then fixed", func(r *placementReview, id string) {
			r.write(added + text)
			r.refresh()
			r.write(added + fixed)
			r.endRound()
			r.expect("round", id, moved, true)
		})
		run("two refreshes", func(r *placementReview, id string) {
			r.write(added + text)
			r.refresh()
			r.write(added + added + text)
			r.refresh()
			r.expect("second refresh", id, moved+10, false)
			r.write(text)
			r.refresh()
			r.expect("undone", id, commentedLine, false)
		})
		run("comment added after a refresh", func(r *placementReview, _ string) {
			r.write(added + text)
			r.refresh()
			later := r.comment(moved)
			r.endRound()
			r.expect("round", later, moved, false)
		})
		run("resumed after an edit", func(r *placementReview, id string) {
			r.resume()
			r.expect("resumed as it was", id, commentedLine, false)
			r.write(added + text)
			r.resume()
			r.expect("resumed", id, moved, false)
			r.write(added + fixed)
			r.endRound()
			r.expect("round", id, moved, true)
		})
		run("fixed while closed", func(r *placementReview, id string) {
			r.write(fixed)
			r.resume()
			r.expect("resumed", id, commentedLine, true)
		})
		run("round", func(r *placementReview, id string) {
			r.write(added + text)
			r.endRound()
			r.expect("round", id, moved, false)
		})
	}
}

// The watcher reads an edit before the reviewer refreshes, so the lines still
// refer to the text before it.
func TestCommentsFollowAnEditTheWatcherSawFirst(t *testing.T) {
	text := numberedLines("line", 60)
	for _, resumed := range []bool{false, true} {
		r := newPlacementReview(t, "files", "plan.md", 0, text)
		id := r.comment(commentedLine)
		f := r.s.FileByPathForTest(r.path)
		edited := numberedLines("added", 10) + text
		r.write(edited)
		r.s.mu.Lock()
		f.PreviousContent, f.roundBaseline = f.Content, true
		f.Content, f.FileHash = edited, fileHash([]byte(edited))
		r.s.mu.Unlock()
		if resumed {
			r.resume()
		} else {
			r.refresh()
		}
		r.expect(fmt.Sprintf("resumed %v", resumed), id, commentedLine+10, false)
	}
}

func TestResumeLeavesAnUnchangedFileAlone(t *testing.T) {
	const text = "return total\nx\ny\nreturn totals\n"
	r := newPlacementReview(t, "files", "plan.md", 0, text)
	id := r.comment(1)
	r.write("return total2\nx\ny\nreturn total\n")
	r.endRound()
	r.expect("round", id, 1, false)
	r.resume()
	r.expect("resumed", id, 1, false)
}
