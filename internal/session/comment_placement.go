package session

import (
	"cmp"
	"strings"

	"github.com/BSH2409/hunkyard/internal/diff"
)

// A pin follows its page, a file comment has no line, and an old-side comment
// refers to the base.
func followsNewText(c Comment) bool {
	return c.DOMAnchor == nil && c.Scope != "file" && c.Side != "old"
}

// Without a line map the old text is unknown and the quoted code decides.
func placeComment(c Comment, lineMap map[int]int, newLines []string) Comment {
	c.StartLine, c.EndLine = remapLines(lineMap, c.StartLine, c.EndLine, max(len(newLines), 1))
	if c.Anchor == "" {
		return c
	}
	if lineMap == nil {
		if found := findAnchorInLines(newLines, c.Anchor, c.StartLine); found > 0 {
			c.StartLine = found
		}
	}
	c.StartLine, c.EndLine, c.Drifted = verifyAndCorrectPosition(newLines, c.Anchor, c.StartLine, max(c.StartLine, c.EndLine))
	return c
}

func findAnchorInLines(lines []string, anchor string, preferredStart int) int {
	anchorLines := strings.Split(anchor, "\n")
	anchorLen := len(anchorLines)
	if anchorLen == 0 || len(lines) < anchorLen {
		return 0
	}

	var matches []int
	for i := 0; i <= len(lines)-anchorLen; i++ {
		candidate := strings.Join(lines[i:i+anchorLen], "\n")
		if candidate == anchor {
			matches = append(matches, i+1)
		}
	}

	if len(matches) == 0 {
		return 0
	}
	if len(matches) == 1 {
		return matches[0]
	}

	best := matches[0]
	bestDist := abs(best - preferredStart)
	for _, m := range matches[1:] {
		d := abs(m - preferredStart)
		if d < bestDist {
			best = m
			bestDist = d
		}
	}
	return best
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

func verifyAndCorrectPosition(newLines []string, anchor string, lcsStart, lcsEnd int) (start, end int, drifted bool) {
	anchorLines := strings.Split(anchor, "\n")
	anchorLen := len(anchorLines)

	if lcsStart >= 1 && lcsStart+anchorLen-1 <= len(newLines) {
		candidate := strings.Join(newLines[lcsStart-1:lcsStart+anchorLen-1], "\n")
		if candidate == anchor {
			return lcsStart, lcsStart + anchorLen - 1, false
		}
		// Edited-but-recognizable: if LCS predicts the same row and the line
		// is still close enough to the original, treat as anchored. Avoids
		// false drift when text was appended/trimmed/tweaked in place.
		if anchorSimilar(candidate, anchor) {
			return lcsStart, lcsStart + anchorLen - 1, false
		}
	}

	found := findAnchorInLines(newLines, anchor, lcsStart)
	if found > 0 {
		return found, found + anchorLen - 1, false
	}

	return lcsStart, lcsEnd, true
}

func anchorSimilar(candidate, anchor string) bool {
	a := strings.TrimSpace(candidate)
	b := strings.TrimSpace(anchor)
	if a == b {
		return true
	}
	if a == "" || b == "" {
		return false
	}
	// Text appended, trimmed, or cut out of the middle: the deleted text must be
	// contiguous, which is what keeps unrelated lines that merely share scattered
	// characters from matching.
	// Gate on a minimum length so trivial anchors (`}`, `return nil`) don't
	// match any longer line that happens to contain them.
	shorter, longer := a, b
	if len(longer) < len(shorter) {
		shorter, longer = longer, shorter
	}
	if len(shorter) >= 8 && (strings.Contains(longer, shorter) || oneMiddleCut(shorter, longer)) {
		return true
	}
	return levenshteinRatio(a, b) >= 0.7
}

// Splits are tried on short's rune boundaries, so a multi-byte rune is either
// kept whole or removed with the rest of the cut.
func oneMiddleCut(short, long string) bool {
	if len(short) >= len(long) {
		return false
	}
	for k := range short {
		if strings.HasPrefix(long, short[:k]) && strings.HasSuffix(long, short[k:]) {
			return true
		}
	}
	return strings.HasPrefix(long, short)
}

func levenshteinRatio(a, b string) float64 {
	ar, br := []rune(a), []rune(b)
	la, lb := len(ar), len(br)
	if la == 0 && lb == 0 {
		return 1
	}
	maxLen := la
	if lb > maxLen {
		maxLen = lb
	}
	d := levenshtein(ar, br)
	return 1 - float64(d)/float64(maxLen)
}

func levenshtein(a, b []rune) int {
	if len(a) < len(b) {
		a, b = b, a
	}
	if len(b) == 0 {
		return len(a)
	}
	prev := make([]int, len(b)+1)
	curr := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		curr[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			del := prev[j] + 1
			ins := curr[j-1] + 1
			sub := prev[j-1] + cost
			m := del
			if ins < m {
				m = ins
			}
			if sub < m {
				m = sub
			}
			curr[j] = m
		}
		prev, curr = curr, prev
	}
	return prev[len(b)]
}

func remapLines(lineMap map[int]int, oldStart, oldEnd, maxLine int) (int, int) {
	s := lineMap[oldStart]
	e := lineMap[oldEnd]
	if s == 0 {
		s = oldStart
	}
	if e == 0 {
		e = oldEnd
	}
	if s > maxLine {
		s = maxLine
	}
	if e > maxLine {
		e = maxLine
	}
	if s < 1 {
		s = 1
	}
	if e < s {
		e = s
	}
	return s, e
}

// The text the lines of the file's comments refer to. In files mode the watcher
// reads edits before the reviewer sees them.
func (f *FileEntry) commentedText() string {
	if f.roundBaseline {
		return cmp.Or(f.refreshedContent, f.PreviousContent)
	}
	return f.Content
}

func (f *FileEntry) commentedTextHash() string {
	if text := f.commentedText(); text != f.Content {
		return fileHash([]byte(text))
	}
	return cmp.Or(f.FileHash, f.savedTextHash)
}

// Run it whenever the reviewer gets a new text between rounds; from is the text
// before, empty when unknown. Comments of another focus refer to other text.
func (s *Session) moveCommentsLocked(f *FileEntry, from string) (moved bool) {
	if f.Lazy || f.Orphaned || f.Content == "" || f.Content == from {
		return false
	}
	if f.roundBaseline {
		// Also without comments: one added now refers to this text.
		f.refreshedContent = f.Content
	}
	if len(f.Comments) == 0 {
		return false
	}
	var lineMap map[int]int
	if from != "" {
		lineMap = diff.MapOldLineToNew(diff.ComputeLineDiff(from, f.Content))
	}
	newLines := diff.SplitLines(f.Content)
	focusKey := focusKeyFor(s.Focus)
	comments := make([]Comment, len(f.Comments))
	for i, c := range f.Comments {
		comments[i] = c
		if followsNewText(c) && visibleInFocusKey(c, focusKey, s.Focus) {
			comments[i] = placeComment(c, lineMap, newLines)
		}
		moved = moved || comments[i].StartLine != c.StartLine || comments[i].EndLine != c.EndLine || comments[i].Drifted != c.Drifted
	}
	f.Comments = comments
	return moved
}

// The file can have changed while the review was closed.
func (s *Session) placeSavedCommentsLocked(f *FileEntry) {
	if s.Focus.Kind == FocusRange || f.Lazy || len(f.Comments) == 0 || f.savedTextHash == f.FileHash {
		return
	}
	f.savedTextHash = f.FileHash
	if !s.moveCommentsLocked(f, "") {
		return
	}
	if s.sessionStarted.Load() == 0 {
		// Startup still sets fields that a write saves.
		s.movedBeforeStart = true
		return
	}
	s.scheduleWrite()
}

func (s *Session) workingTreeFilesWithComments(files []*FileEntry) []*FileEntry {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.Focus.Kind == FocusRange {
		return nil
	}
	commented := map[string]bool{}
	for _, f := range s.Files {
		commented[f.Path] = len(f.Comments) > 0
	}
	var out []*FileEntry
	for _, f := range files {
		if commented[f.Path] || commented[f.OldPath] {
			out = append(out, f)
		}
	}
	return out
}
