package preferences

import (
	"encoding/json"
	"time"
)

type sessionState struct {
	InjectedRuleIDs   []string                 `json:"injected_rule_ids"`
	LoadReasons       map[string]string        `json:"load_reasons,omitempty"`
	CommitRequested   bool                     `json:"commit_requested"`
	StopBlockedTurn   string                   `json:"stop_blocked_turn,omitempty"`
	TurnDiffDigest    string                   `json:"turn_diff_digest,omitempty"`
	TurnAddedLines    []string                 `json:"turn_added_lines,omitempty"`
	TurnStart         *turnStart               `json:"turn_start,omitempty"`
	NotifiedBatchIDs  []string                 `json:"notified_batch_ids,omitempty"`
	InterruptedAt     string                   `json:"interrupted_at,omitempty"`
	WakeToken         string                   `json:"wake_token,omitempty"`
	Epoch             int                      `json:"epoch,omitempty"`
	Turn              int                      `json:"turn,omitempty"`
	EpochStartedAt    string                   `json:"epoch_started_at,omitempty"`
	Exposures         map[string]ruleExposure  `json:"exposures,omitempty"`
	PendingEdits      map[string]gradingSample `json:"pending_edits,omitempty"`
	PushedBranch      *pushedBranch            `json:"pushed_branch,omitempty"`
	ReviewSuggestions int                      `json:"review_suggestions,omitempty"`
	// IsInterviewing lasts until the user says go or the agent edits a file.
	IsInterviewing bool   `json:"is_interviewing,omitempty"`
	HasInterviewed bool   `json:"has_interviewed,omitempty"`
	UpdatedAt      string `json:"updated_at"`
}

func (s *Store) sessionPath(sessionID string) string {
	return s.dataPath("sessions", digest(sessionID)+".json")
}

func (s *Store) loadSession(sessionID string) sessionState {
	var state sessionState
	data, err := regularFile(s.sessionPath(sessionID))
	if err != nil || json.Unmarshal(data, &state) != nil {
		return sessionState{}
	}
	return state
}

func (s *Store) updateSession(sessionID string, fn func(*sessionState)) error {
	if err := ensureDirectory(s.dataPath("sessions")); err != nil {
		return err
	}
	name := s.sessionPath(sessionID)
	return withFileLock(name+".lock", false, func() error {
		state := s.loadSession(sessionID)
		fn(&state)
		state.InjectedRuleIDs = sortedUnique(state.InjectedRuleIDs)
		state.UpdatedAt = s.config.Clock().UTC().Format(time.RFC3339)
		encoded, err := json.Marshal(state)
		if err != nil {
			return err
		}
		return atomicReplace(name, encoded)
	})
}

type ruleExposure struct {
	Epoch       int    `json:"epoch"`
	Turn        int    `json:"turn"`
	ContentHash string `json:"content_hash"`
	Via         string `json:"via"`
}

func ruleContentHash(r rule) string { return digest(personaBullet(r))[:16] }

func (state *sessionState) isPresent(r rule) bool {
	exposure, shown := state.Exposures[textField(r["id"])]
	return shown && exposure.Epoch == state.Epoch && exposure.ContentHash == ruleContentHash(r)
}

func (state *sessionState) noteExposures(rules []rule, via string) {
	for _, r := range rules {
		if state.Exposures == nil {
			state.Exposures = map[string]ruleExposure{}
		}
		id := textField(r["id"])
		state.Exposures[id] = ruleExposure{Epoch: state.Epoch, Turn: state.Turn, ContentHash: ruleContentHash(r), Via: via}
		state.InjectedRuleIDs = append(state.InjectedRuleIDs, id)
	}
}

func (state *sessionState) startEpoch(at string) {
	state.Epoch++
	state.EpochStartedAt = at
}

func absentRules(rules []rule, state sessionState) []rule {
	var absent []rule
	for _, r := range rules {
		if !state.isPresent(r) {
			absent = append(absent, r)
		}
	}
	return absent
}

func (state *sessionState) noteLoads(reasons map[string]string) {
	for id, reason := range reasons {
		if state.LoadReasons == nil {
			state.LoadReasons = map[string]string{}
		}
		if _, known := state.LoadReasons[id]; !known {
			state.LoadReasons[id] = reason
		}
	}
}

func idsOf(rules []rule) []string {
	ids := []string{}
	for _, r := range rules {
		ids = append(ids, textField(r["id"]))
	}
	return ids
}

func reasonsFor(ids []string, reason string) map[string]string {
	reasons := map[string]string{}
	for _, id := range ids {
		reasons[id] = reason
	}
	return reasons
}
