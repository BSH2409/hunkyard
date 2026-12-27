package preferences

import (
	"cmp"
	"encoding/json"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
)

// The lists of Inventory.Performance, in the order they are listed. Each
// holds what the user can act on: reword or pin what was said again or
// ignored, retire or mute what rarely helps, drop what is not sent.
const (
	PerformanceSaidAgain    = "said_again"
	PerformanceIgnored      = "ignored"
	PerformanceRarelyUseful = "rarely_useful"
	PerformanceNotSent      = "not_sent"
)

var performanceLists = []string{PerformanceSaidAgain, PerformanceIgnored, PerformanceRarelyUseful, PerformanceNotSent}

// performanceWindow is how far back sends and repeated observations count.
const performanceWindow = 7 * 24 * time.Hour

// minimumIgnored is how many graded edits must break a rule their context
// held; one alone can be chance.
const minimumIgnored = 2

// A rule rarely helps when it cost at least costlyTokens in the window and
// at most rarelyUsefulShare of at least minimumEvidence graded edits needed it.
const (
	costlyTokens      = 1000
	rarelyUsefulShare = 0.2
	minimumEvidence   = 3
)

// sessionReaders is how many session files are read at once; a week of work
// leaves over a thousand small ones.
const sessionReaders = 8

// PerformanceItem is one rule or pack of a performance list.
type PerformanceItem struct {
	List   string `json:"list"`
	RuleID string `json:"rule_id,omitempty"`
	Pack   string `json:"pack,omitempty"`
}

// ruleUse is what the store recorded lately about the rules in use.
type ruleUse struct {
	since   time.Time            // when the performance window starts
	sends   map[string][]string  // the keys of the sessions a rule was sent to in the window, by rule ID
	changed map[string]time.Time // when the user last changed a rule, by rule ID
}

// recentUse reads the sessions updated in the performance window and the
// activity log.
func (s *Store) recentUse() ruleUse {
	use := ruleUse{since: s.config.Clock().Add(-performanceWindow), sends: map[string][]string{}, changed: map[string]time.Time{}}
	entries, _ := os.ReadDir(s.dataPath("sessions"))
	sent := make([][]string, len(entries))
	var readers sync.WaitGroup
	for worker := range sessionReaders {
		readers.Go(func() {
			for i := worker; i < len(entries); i += sessionReaders {
				sent[i] = s.rulesSentSince(entries[i], use.since)
			}
		})
	}
	readers.Wait()
	for i, entry := range entries {
		for _, id := range sent[i] {
			use.sends[id] = append(use.sends[id], strings.TrimSuffix(entry.Name(), ".json"))
		}
	}
	events, _ := s.readActivity()
	for _, event := range events {
		if at := recordedAt(event.At); event.Kind == activityCurated && at.After(use.changed[event.RuleID]) {
			use.changed[event.RuleID] = at
		}
	}
	return use
}

// rulesSentSince is the rules the session stored in entry received, or none
// when it was last updated before since.
func (s *Store) rulesSentSince(entry os.DirEntry, since time.Time) []string {
	if !strings.HasSuffix(entry.Name(), ".json") || !entry.Type().IsRegular() {
		return nil
	}
	var state struct {
		InjectedRuleIDs []string `json:"injected_rule_ids"`
		UpdatedAt       string   `json:"updated_at"`
	}
	data, err := regularFile(s.dataPath("sessions", entry.Name()))
	if err != nil || json.Unmarshal(data, &state) != nil || recordedAt(state.UpdatedAt).Before(since) {
		return nil
	}
	return sortedUnique(state.InjectedRuleIDs)
}

// recordedAt is the zero time for a stamp that cannot be read.
func recordedAt(stamp string) time.Time {
	at, _ := time.Parse(time.RFC3339, stamp)
	return at
}

// saidAgain counts the observations of r in the window that came after the
// rule existed and after the user last changed it, and those among them
// from a session the rule was sent to.
func (use ruleUse) saidAgain(r rule) (times, sent int) {
	id := textField(r["id"])
	observations, _ := mapArray(r["observations"])
	for _, observation := range observations {
		at := recordedAt(textField(observation["captured_at"]))
		if at.Before(use.since) || !at.After(recordedAt(textField(r["created_at"]))) || !at.After(use.changed[id]) {
			continue
		}
		times++
		if slices.Contains(use.sends[id], textField(observation["session_key"])) {
			sent++
		}
	}
	return times, sent
}

// performance is the live rules and packs worth a look, each in the first
// list it belongs to, those that matter most first.
func (s *Store) performance(rules []InventoryRule, packs []packEntry, scores ruleScores, use ruleUse) []PerformanceItem {
	byList := map[string][]InventoryRule{}
	activeRepositories := map[string]bool{}
	for _, r := range rules {
		if r.SentSessions > 0 {
			activeRepositories[r.RepoKey] = true
		}
	}
	for _, r := range rules {
		if r.Status != "active" && r.Status != "core" {
			continue
		}
		if list := s.performanceList(r, scores, use, activeRepositories); list != "" {
			byList[list] = append(byList[list], r)
		}
	}
	weight := map[string]func(InventoryRule) float64{
		PerformanceSaidAgain:    func(r InventoryRule) float64 { return float64(r.SaidAgain) },
		PerformanceIgnored:      func(r InventoryRule) float64 { return r.Graded.Ignored },
		PerformanceRarelyUseful: func(r InventoryRule) float64 { return float64(r.SentTokens) },
	}
	items := []PerformanceItem{}
	for _, list := range performanceLists {
		if heaviest := weight[list]; heaviest != nil {
			slices.SortStableFunc(byList[list], func(a, b InventoryRule) int { return cmp.Compare(heaviest(b), heaviest(a)) })
		}
		for _, r := range byList[list] {
			items = append(items, PerformanceItem{List: list, RuleID: r.ID})
		}
	}
	if len(use.sends) > 0 {
		for _, name := range unsentPacks(rules, packs, use) {
			items = append(items, PerformanceItem{List: PerformanceNotSent, Pack: name})
		}
	}
	return items
}

// performanceList is the first list r belongs to, or "". A rule of a
// repository no session worked in lately is not counted as unsent.
func (s *Store) performanceList(r InventoryRule, scores ruleScores, use ruleUse, activeRepositories map[string]bool) string {
	switch {
	case r.SaidAgain > 0:
		return PerformanceSaidAgain
	case r.Graded != nil && r.Graded.Ignored >= minimumIgnored && s.ignoredSinceChange(r.ID, scores, use):
		return PerformanceIgnored
	case r.SentTokens >= costlyTokens && r.Graded.rarelyUseful():
		return PerformanceRarelyUseful
	case r.IsEditable && r.SentSessions == 0 && activeRepositories[r.RepoKey] && recordedAt(r.CreatedAt).Before(use.since):
		return PerformanceNotSent
	}
	return ""
}

// ignoredSinceChange is whether an edit broke the rule as it reads now. The
// activity log forgets changes after activityRetention, so older grades do
// not count.
func (s *Store) ignoredSinceChange(id string, scores ruleScores, use ruleUse) bool {
	newest := time.Time{}
	for score := range maps.Values(scores[id]) {
		if at := recordedAt(score.ignoredAt()); at.After(newest) {
			newest = at
		}
	}
	return newest.After(use.changed[id]) && newest.After(s.config.Clock().Add(-activityRetention))
}

func (g *RuleGrades) rarelyUseful() bool {
	if g == nil {
		return false
	}
	evidence := g.Useful + g.NotUseful
	return evidence >= minimumEvidence && g.Useful <= rarelyUsefulShare*evidence
}

// unsentPacks names the enabled packs installed before the window whose
// rules reached no session. It leaves out packs whose reading or use the
// sessions do not show: those with rules the agent reads on demand, and
// those limited to some repositories.
func unsentPacks(rules []InventoryRule, packs []packEntry, use ruleUse) []string {
	deliveries := packDeliveries(rules)
	names := []string{}
	for _, entry := range packs {
		readOnDemand := packPromptDelivery() == packPromptPull && slices.ContainsFunc(entry.Files, func(file packFile) bool { return file.Tier == packTierPrompt })
		limited := entry.Scope == "repository" || len(entry.Reach) > 0
		if entry.Disabled || deliveries[entry.Name].rules > 0 || readOnDemand || limited || entry.Rules == 0 || !recordedAt(entry.ImportedAt).Before(use.since) {
			continue
		}
		names = append(names, entry.Name)
	}
	return names
}
