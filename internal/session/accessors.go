package session

import "github.com/BSH2409/hunkyard/internal/vcs"

func (s *Session) RLock()   { s.mu.RLock() }
func (s *Session) RUnlock() { s.mu.RUnlock() }
func (s *Session) Lock()    { s.mu.Lock() }
func (s *Session) Unlock()  { s.mu.Unlock() }

// Must be called before publishing the session pointer to other goroutines.
func (s *Session) MarkSessionStarted() {
	s.sessionStarted.Store(1)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.movedBeforeStart {
		s.movedBeforeStart = false
		s.scheduleWrite()
	}
}

func (s *Session) PickerContext() (vcs.VCS, string, Focus) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.VCS, s.RepoRoot, s.Focus
}

func (s *Session) FilterFilesAtRound(files []SessionFileInfo, round int) []SessionFileInfo {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]SessionFileInfo, 0, len(files))
	for _, f := range files {
		byRound := s.RoundSnapshots[f.Path]
		if byRound == nil {
			continue
		}
		if _, ok := byRound[round]; !ok {
			continue
		}
		out = append(out, f)
	}
	return out
}

// Caller must hold RLock when concurrent mutation is possible.
func (s *Session) AvailableRounds() []int { return s.availableRounds() }

// Caller must hold RLock when concurrent mutation is possible.
func (s *Session) RoundSnapshotForFile(path string, round int) (RoundSnapshot, bool) {
	return s.roundSnapshotForFile(path, round)
}

func (s *Session) HunkyardJSONPath() string { return s.hunkyardJSONPath() }

func (s *Session) Notify(event SSEEvent) { s.notify(event) }

func (s *Session) LoadHunkyardJSON() { s.loadHunkyardJSON() }

func (s *Session) ClearReviewComments() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reviewComments = nil
}

func (s *Session) SetLiveRoundStart(fn func(prevRound, newRound int)) {
	s.liveRoundStart = fn
}

func (s *Session) SetOnRoundReady(fn func(round int)) {
	s.onRoundReady = fn
}

func (s *Session) SetWaitingForAgent(v bool) { s.setWaitingForAgent(v) }

// Caller must hold RLock when concurrent mutation is possible.
func (s *Session) ReviewComments() []Comment { return s.reviewComments }

func ExtractAnchor(content string, startLine, endLine int) string {
	return extractAnchor(content, startLine, endLine)
}

func RandomReviewCommentID() string { return randomReviewCommentID() }
