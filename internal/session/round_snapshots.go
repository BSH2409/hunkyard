package session

import "time"

// Lock contract: caller MUST hold s.mu for writing OR be the only goroutine
// that could observe s.RoundSnapshots (constructor pre-SetSession).
func (s *Session) captureRoundSnapshot(round int) {
	if s.Mode != "files" {
		return
	}
	if round < 1 {
		return
	}
	if s.RoundSnapshots == nil {
		s.RoundSnapshots = make(map[string]map[int]RoundSnapshot)
	}
	now := time.Now().UTC()
	for i, f := range s.Files {
		if f == nil || f.Lazy || f.Status == "deleted" {
			continue
		}
		byRound := s.RoundSnapshots[f.Path]
		if byRound == nil {
			byRound = make(map[int]RoundSnapshot)
			s.RoundSnapshots[f.Path] = byRound
		}
		if _, ok := byRound[round]; ok {
			continue
		}
		byRound[round] = RoundSnapshot{
			Content:    f.Content,
			Status:     f.Status,
			Position:   i,
			CapturedAt: now,
		}
	}
}

// Caller must hold s.mu (RLock is sufficient).
func (s *Session) roundSnapshotForFile(path string, round int) (RoundSnapshot, bool) {
	if s.RoundSnapshots == nil {
		return RoundSnapshot{}, false
	}
	byRound := s.RoundSnapshots[path]
	if byRound == nil {
		return RoundSnapshot{}, false
	}
	rs, ok := byRound[round]
	return rs, ok
}

// The returned Comments carry the *current* Resolved / ResolvedRound values,
// NOT the state as of `round`. This is by design: ResolvedRound is on the
// wire so the frontend can compute round-faithful resolution state itself;
// callers MUST inspect both fields rather than trust Resolved alone. Caller
// must hold s.mu (RLock is sufficient).
func commentsAtOrBeforeRound(comments []Comment, round int) []Comment {
	if round <= 0 {
		return nil
	}
	// comments[:0:0] forces a fresh backing array on the first append so we
	// never alias the caller's slice header — the function returns a filtered
	// view, not an in-place mutation of the input.
	out := comments[:0:0]
	for _, c := range comments {
		if c.ReviewRound > round {
			continue
		}
		if len(c.Replies) > 0 {
			c.Replies = repliesAtOrBeforeRound(c.Replies, round, c.ReviewRound)
		}
		out = append(out, c)
	}
	return out
}

// A reply with ReviewRound == 0 (legacy / pre-feature data) inherits
// parentRound.
func repliesAtOrBeforeRound(replies []Reply, round, parentRound int) []Reply {
	out := make([]Reply, 0, len(replies))
	for _, r := range replies {
		effective := r.ReviewRound
		if effective == 0 {
			effective = parentRound
		}
		if effective <= round {
			out = append(out, r)
		}
	}
	return out
}

// Caller must hold s.mu (RLock is sufficient).
func (s *Session) availableRounds() []int {
	if len(s.RoundSnapshots) == 0 {
		return nil
	}
	seen := make(map[int]struct{})
	for _, byRound := range s.RoundSnapshots {
		for r := range byRound {
			seen[r] = struct{}{}
		}
	}
	out := make([]int, 0, len(seen))
	for r := range seen {
		out = append(out, r)
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j-1] > out[j]; j-- {
			out[j-1], out[j] = out[j], out[j-1]
		}
	}
	return out
}
