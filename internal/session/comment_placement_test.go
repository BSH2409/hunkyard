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

func TestOneMiddleCut(t *testing.T) {
	tests := []struct {
		name  string
		short string
		long  string
		want  bool
	}{
		{"single cut from the middle", "abef", "abcdef", true},
		{"cut leaves only a prefix", "ab", "abcdef", true},
		{"cut leaves only a suffix", "ef", "abcdef", true},
		{"empty short", "", "abcdef", true},
		{"two separate cuts", "abde", "abcdexf", false},
		{"reordered", "efab", "abcdef", false},
		{"not shorter", "abcdef", "abcdef", false},
		{"longer than long", "abcdefg", "abcdef", false},
		{"multi-byte rune kept whole", "a—f", "a—cdf", true},
		{"multi-byte rune cut entirely", "af", "a—f", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := oneMiddleCut(tt.short, tt.long); got != tt.want {
				t.Errorf("oneMiddleCut(%q, %q) = %v, want %v",
					tt.short, tt.long, got, tt.want)
			}
		})
	}
}

func TestAnchorSimilar(t *testing.T) {
	tests := []struct {
		name      string
		candidate string
		anchor    string
		want      bool
	}{
		{"identical", "foo bar", "foo bar", true},
		{"trim whitespace", "  foo bar  ", "foo bar", true},
		{"appended text", "foo bar baz qux", "foo bar baz", true},
		{"trimmed text", "foo bar baz", "foo bar baz qux", true},
		{"minor edit", "the quick brown fox", "the quick brn fox", true},
		{"one contiguous cut from the middle", `continue.{" "}`, `continue. If this organization has no locations yet,{" "}`, true},
		{"wrapped at both ends", "if err := doSomething(arg); err != nil {", "doSomething(arg)", true},
		{"scattered chars in unrelated call", "return nil, err", `return fmt.Errorf("failed to open config file %q: %w", path, err)`, false},
		{"shared prefix different statement", "t.Fatal(err)", `t.Fatalf("unexpected error reading %s: %v", path, err)`, false},
		{"lock semantics changed", "s.mu.Unlock()", "defer s.mu.RUnlock()", false},
		{"short anchor not trivially contained", "} else {", "}", false},
		{"short anchor too generic", "x = foo()", "x = 1", false},
		{"empty candidate", "", "foo bar", false},
		{"empty anchor", "foo bar", "", false},
		{"unrelated", "the quick brown fox", "lorem ipsum dolor", false},
		{"heavy rewrite", "foo bar baz", "completely different text here", false},
		{"multi-line minor edit", "line one\nline two changed", "line one\nline two", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := anchorSimilar(tt.candidate, tt.anchor); got != tt.want {
				t.Errorf("anchorSimilar(%q, %q) = %v, want %v",
					tt.candidate, tt.anchor, got, tt.want)
			}
		})
	}
}

func TestFindAnchorInLines(t *testing.T) {
	tests := []struct {
		name           string
		lines          []string
		anchor         string
		preferredStart int
		want           int
	}{
		{
			name:           "no match returns 0",
			lines:          []string{"alpha", "beta", "gamma"},
			anchor:         "delta",
			preferredStart: 1,
			want:           0,
		},
		{
			name:           "single match",
			lines:          []string{"alpha", "beta", "gamma"},
			anchor:         "beta",
			preferredStart: 1,
			want:           2,
		},
		{
			name:           "multiple matches picks closest to preferred",
			lines:          []string{"x", "y", "x", "y", "x"},
			anchor:         "x",
			preferredStart: 5,
			want:           5,
		},
		{
			name:           "multiple matches picks closest lower",
			lines:          []string{"x", "y", "x", "y", "x"},
			anchor:         "x",
			preferredStart: 2,
			want:           1,
		},
		{
			name:           "empty anchor returns 0",
			lines:          []string{"alpha", "beta"},
			anchor:         "",
			preferredStart: 1,
			want:           0,
		},
		{
			name:           "multi-line anchor",
			lines:          []string{"a", "b", "c", "a", "b", "d"},
			anchor:         "a\nb",
			preferredStart: 4,
			want:           4,
		},
		{
			name:           "anchor longer than lines returns 0",
			lines:          []string{"a"},
			anchor:         "a\nb",
			preferredStart: 1,
			want:           0,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := findAnchorInLines(tt.lines, tt.anchor, tt.preferredStart)
			if got != tt.want {
				t.Errorf("findAnchorInLines() = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestRemapLines(t *testing.T) {
	tests := []struct {
		name     string
		lineMap  map[int]int
		oldStart int
		oldEnd   int
		maxLine  int
		wantS    int
		wantE    int
	}{
		{
			name:     "both lines in map",
			lineMap:  map[int]int{5: 7, 10: 12},
			oldStart: 5,
			oldEnd:   10,
			maxLine:  20,
			wantS:    7,
			wantE:    12,
		},
		{
			name:     "neither in map falls back to original",
			lineMap:  map[int]int{},
			oldStart: 3,
			oldEnd:   8,
			maxLine:  20,
			wantS:    3,
			wantE:    8,
		},
		{
			name:     "start exceeds maxLine gets clamped",
			lineMap:  map[int]int{},
			oldStart: 25,
			oldEnd:   30,
			maxLine:  10,
			wantS:    10,
			wantE:    10,
		},
		{
			name:     "end less than start gets corrected",
			lineMap:  map[int]int{5: 10, 8: 4},
			oldStart: 5,
			oldEnd:   8,
			maxLine:  20,
			wantS:    10,
			wantE:    10,
		},
		{
			name:     "start below 1 gets clamped to 1",
			lineMap:  map[int]int{1: 0},
			oldStart: 1,
			oldEnd:   5,
			maxLine:  20,
			wantS:    1,
			wantE:    5,
		},
		{
			name:     "only start in map",
			lineMap:  map[int]int{3: 6},
			oldStart: 3,
			oldEnd:   7,
			maxLine:  20,
			wantS:    6,
			wantE:    7,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, e := remapLines(tt.lineMap, tt.oldStart, tt.oldEnd, tt.maxLine)
			if s != tt.wantS || e != tt.wantE {
				t.Errorf("remapLines() = (%d, %d), want (%d, %d)", s, e, tt.wantS, tt.wantE)
			}
		})
	}
}
