package session

import "time"

// Snapshots are persisted in <folder>/snapshots.json — never in the review
// file. Agent tooling that reads review.json must remain insulated from the
// (potentially large) per-round bodies.
type RoundSnapshot struct {
	Content string `json:"content"`
	Status  string `json:"status,omitempty"`
	// Position pins display order at this round so the timeline can render rounds
	// in their original layout even if the session-level file list reorders later.
	Position   int       `json:"position"`
	CapturedAt time.Time `json:"captured_at"`
}

func CloneRoundSnapshots(src map[string]map[int]RoundSnapshot) map[string]map[int]RoundSnapshot {
	if len(src) == 0 {
		return map[string]map[int]RoundSnapshot{}
	}
	dst := make(map[string]map[int]RoundSnapshot, len(src))
	for path, byRound := range src {
		inner := make(map[int]RoundSnapshot, len(byRound))
		for r, rs := range byRound {
			inner[r] = rs
		}
		dst[path] = inner
	}
	return dst
}
