package session

import "fmt"

func (s *Session) RefreshWorkingTree() error {
	s.mu.Lock()
	mode, kind, base := s.Mode, s.Focus.Kind, s.BaseBranchName
	pinnedBase := ""
	if s.Branch == base {
		// The merge base of a branch with itself is HEAD, which moves with
		// every commit; see resolveSessionStartBaseRef.
		pinnedBase = s.BaseRef
	}
	if kind == FocusRange {
		s.mu.Unlock()
		return fmt.Errorf("this review is pinned to commits; switch to the working tree to include staged and unstaged changes")
	}
	if mode != "git" {
		s.rereadFileContents(true)
		moved := false
		for _, f := range s.Files {
			moved = s.moveCommentsLocked(f, f.commentedText()) || moved
		}
		if moved {
			s.scheduleWrite()
		}
		s.stale = false
		s.mu.Unlock()
		s.RefreshDiffs()
		s.notify(SSEEvent{Type: "base-changed"})
		return nil
	}
	s.mu.Unlock()
	if base == "" {
		return fmt.Errorf("no base branch to refresh against")
	}
	return s.loadAgainstBase(base, pinnedBase)
}
