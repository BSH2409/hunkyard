package session

import (
	"cmp"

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
	drift := 0
	c.StartLine, c.EndLine, drift = verifyAndCorrectPosition(newLines, c.Anchor, c.StartLine, max(c.StartLine, c.EndLine))
	c.Drifted = drift != 0
	return c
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
