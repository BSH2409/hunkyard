package preferences

import (
	"bytes"
	"cmp"
	"os"
	"slices"
	"time"

	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/strictjson"
)

const (
	deliveryClassic = "classic"
	deliveryRanked  = "ranked"
)

func (s *Store) deliveryMode() string {
	if mode := os.Getenv("HUNKYARD_PREFERENCES_DELIVERY"); slices.Contains(config.PreferencesDeliveryModes, mode) {
		return mode
	}
	global, _, _ := config.LoadConfigFile(config.GlobalConfigPath())
	if global.PreferencesDelivery != "" {
		return global.PreferencesDelivery
	}
	return deliveryRanked
}

const workingSetBudgetTokens = 400

func workingSet(rules []rule, state sessionState, repoKey string) []rule {
	var candidates []rule
	for _, r := range rules {
		scope := record(r["scope"])
		inScope := scope["kind"] == "global" || scope["kind"] == "repository" && scope["repo_key"] == repoKey
		exposure, shown := state.Exposures[textField(r["id"])]
		if inScope && shown && exposure.Epoch == state.Epoch-1 && r["status"] == "active" && !isCoreRule(r) {
			candidates = append(candidates, r)
		}
	}
	slices.SortStableFunc(candidates, func(a, b rule) int {
		left, right := textField(a["id"]), textField(b["id"])
		if byTurn := cmp.Compare(state.Exposures[right].Turn, state.Exposures[left].Turn); byTurn != 0 {
			return byTurn
		}
		return cmp.Compare(left, right)
	})
	var kept []rule
	for _, r := range candidates {
		if estimatedTokens(selectionText(append(slices.Clone(kept), r))) > workingSetBudgetTokens {
			break
		}
		kept = append(kept, r)
	}
	return kept
}

func latestCompactionAt(tail []byte, session string) string {
	latest := ""
	for _, line := range bytes.Split(tail, []byte("\n")) {
		var entry map[string]any
		if strictjson.Decode(line, &entry) != nil || entry["isCompactSummary"] != true {
			continue
		}
		if recorded := textField(entry["sessionId"]); recorded != "" && recorded != session {
			continue
		}
		if at := textField(entry["timestamp"]); at > latest {
			latest = at
		}
	}
	return latest
}

// compactionGrace covers a host that writes its summary just after the
// SessionStart hook that already started the epoch.
const compactionGrace = time.Minute

func compactionStartsEpoch(compactedAt, epochStartedAt string) bool {
	compacted, err := time.Parse(time.RFC3339, compactedAt)
	if err != nil {
		return false
	}
	started, err := time.Parse(time.RFC3339, epochStartedAt)
	return err != nil || compacted.After(started.Add(compactionGrace))
}

// recoverCompaction starts a new epoch when the transcript shows a compaction
// no hook announced, and returns the rules to send again: the core rules, the
// standing rules and the working set.
func (s *Store) recoverCompaction(payload map[string]any, session, repo string) []rule {
	if session == "" {
		return nil
	}
	compactedAt := latestCompactionAt(s.transcriptTail(payload), session)
	if !compactionStartsEpoch(compactedAt, s.loadSession(session).EpochStartedAt) {
		return nil
	}
	current, err := s.loadCurrent()
	if err != nil || current == nil {
		return nil
	}
	rules := s.deliverableRules(current.Rules.rules, textField(payload["cwd"]), repo)
	core := selectCore(rules, repo)
	standing := s.standingRules(rules, repo, textField(payload["cwd"]))
	var restored []rule
	_ = s.updateSession(session, func(state *sessionState) {
		if !compactionStartsEpoch(compactedAt, state.EpochStartedAt) {
			return
		}
		state.startEpoch(compactedAt)
		restored = slices.Concat(core.rules, state.noteContextStart(rules, core.rules, standing, repo, true, sessionStartLimit))
	})
	return restored
}
