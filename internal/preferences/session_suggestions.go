package preferences

import (
	"fmt"
	"strings"

	"github.com/BSH2409/hunkyard/internal/config"
)

// The tip goes where Hunkyard already speaks: doctor, the session-start
// summary and the Yard's help, never the status line, which would show it for
// good.
const autoPolishTipText = "Tip: auto polish is off. Turn it on to keep rules merged and clearly worded: set preferences_maintenance.polish.auto to true, or press P in the Yard to polish now."

func autoPolishHasWork(rules []InventoryRule, run autoPolishRun) bool {
	return len(changedPolishScopes(Inventory{Rules: rules}, run)) > 0
}

func autoPolishTip(p config.PreferencesMaintenance, rules []InventoryRule, run autoPolishRun) string {
	if p.Host == "" || p.Polish.Enabled() || !autoPolishHasWork(rules, run) {
		return ""
	}
	return autoPolishTipText
}

func (s *Store) AutoPolishTip(p config.PreferencesMaintenance, rules []InventoryRule) string {
	return autoPolishTip(p, rules, s.lastAutoPolish())
}

func generationRules(current *generation) []InventoryRule {
	items := []InventoryRule{}
	if current != nil {
		for _, r := range current.Rules.rules {
			items = append(items, inventoryRule(r, nil))
		}
	}
	return items
}

type inboxCounts struct{ conflicts, duplicates, observations int }

func (s *Store) sessionInbox(current *generation, items []InventoryRule) inboxCounts {
	counts := inboxCounts{observations: s.unprocessedCount(current)}
	if current == nil {
		return counts
	}
	separated := map[[2]string]bool{}
	for _, pair := range s.separatedPairs() {
		separated[pair] = true
	}
	counts.conflicts = len(conflictSuggestions(items))
	counts.duplicates = len(duplicateSuggestions(current.Rules.rules, items, separated))
	return counts
}

func (c inboxCounts) line() string {
	parts := []string{}
	for _, part := range []struct {
		count        int
		one, several string
	}{{c.conflicts, "conflict", "conflicts"}, {c.duplicates, "duplicate", "duplicates"}, {c.observations, "observation", "observations"}} {
		switch {
		case part.count == 1:
			parts = append(parts, "1 "+part.one)
		case part.count > 1:
			parts = append(parts, fmt.Sprintf("%d %s", part.count, part.several))
		}
	}
	if len(parts) == 0 {
		return ""
	}
	verb := "are"
	if len(parts) == 1 && strings.HasPrefix(parts[0], "1 ") {
		verb = "is"
	}
	listed := parts[0]
	if len(parts) > 1 {
		listed = strings.Join(parts[:len(parts)-1], ", ") + " and " + parts[len(parts)-1]
	}
	return listed + " " + verb + " waiting: /yard in Claude Code, or hunkyard preferences yard in a terminal."
}
