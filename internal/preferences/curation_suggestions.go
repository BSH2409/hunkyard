package preferences

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
)

const (
	staleCandidateAge   = 30 * 24 * time.Hour
	duplicateSimilarity = 0.5
)

// suggestions lists the inbox in order: conflicts, duplicates, pending
// observations, stale candidates. rules and items share an order (newest
// first), which also orders the suggestions of each kind.
func (s *Store) suggestions(rules []rule, items []InventoryRule, observations []InventoryObservation) []Suggestion {
	result := conflictSuggestions(items)
	separated := map[[2]string]bool{}
	for _, pair := range s.separatedPairs() {
		separated[pair] = true
	}
	duplicates := duplicateSuggestions(rules, items, separated)
	result = append(result, duplicates...)
	for _, o := range observations {
		result = append(result, newSuggestion("observation", []string{o.ID}, Suggestion{ObservationID: o.ID, RuleIDs: []string{}, Reason: "A captured observation is waiting: create a rule from it or ignore it."}))
	}
	grouped := []string{}
	for _, duplicate := range duplicates {
		grouped = append(grouped, duplicate.RuleIDs...)
	}
	now := s.config.Clock()
	for _, item := range items {
		updated, err := time.Parse(time.RFC3339Nano, item.UpdatedAt)
		if item.Status != "candidate" || err != nil || now.Sub(updated) < staleCandidateAge || slices.Contains(grouped, item.ID) {
			continue
		}
		days := int(now.Sub(updated) / (24 * time.Hour))
		reason := fmt.Sprintf("This candidate has not changed for %d days: accept or retire it.", days)
		result = append(result, newSuggestion("stale_candidate", []string{item.ID}, Suggestion{Reason: reason, AgeDays: days}))
	}
	return result
}

// newSuggestion fills in the kind, the sorted rule IDs and the key derived
// from ids.
func newSuggestion(kind string, ids []string, suggestion Suggestion) Suggestion {
	sorted := sortedUnique(ids)
	suggestion.Kind = kind
	suggestion.Key = kind + ":" + digest(strings.Join(sorted, "\x00"))[:12]
	if suggestion.RuleIDs == nil {
		suggestion.RuleIDs = sorted
	}
	return suggestion
}

func conflictSuggestions(items []InventoryRule) []Suggestion {
	conflicted := []InventoryRule{}
	for _, item := range items {
		if item.Status == "conflicted" {
			conflicted = append(conflicted, item)
		}
	}
	result := []Suggestion{}
	for _, group := range connectedGroups(len(conflicted), func(i, j int) bool {
		return slices.Contains(conflicted[i].ConflictsWith, conflicted[j].ID) || slices.Contains(conflicted[j].ConflictsWith, conflicted[i].ID)
	}) {
		ids := []string{}
		for _, i := range group {
			ids = append(ids, conflicted[i].ID)
		}
		result = append(result, newSuggestion("conflict", ids, Suggestion{Reason: fmt.Sprintf("These %d rules conflict: keep one of them.", len(ids))}))
	}
	return result
}

func duplicateSuggestions(rules []rule, items []InventoryRule, separated map[[2]string]bool) []Suggestion {
	type member struct {
		item   InventoryRule
		key    string
		tokens []string
	}
	members := []member{}
	for i, item := range items {
		if item.IsEditable && slices.Contains([]string{"active", "core", "candidate"}, item.Status) {
			members = append(members, member{item, strippedDirectiveKey(rules[i]), refinementTokens(item.Directive)})
		}
	}
	result := []Suggestion{}
	for _, group := range connectedGroups(len(members), func(i, j int) bool {
		a, b := members[i], members[j]
		similar := a.key == b.key || hasSimilarTokens(a.tokens, b.tokens)
		return similar && !separated[[2]string{min(a.item.ID, b.item.ID), max(a.item.ID, b.item.ID)}]
	}) {
		if len(group) < 2 {
			continue
		}
		ids, repos, global, sameKey := []string{}, []string{}, false, true
		retain := members[group[0]].item
		for _, i := range group {
			m := members[i]
			ids = append(ids, m.item.ID)
			repos = append(repos, m.item.RepoKey)
			global = global || m.item.ScopeKind == "global"
			sameKey = sameKey && m.key == members[group[0]].key
			if retainOrder(m.item, retain) < 0 {
				retain = m.item
			}
		}
		suggestion := Suggestion{RetainID: retain.ID, ScopeKind: "global"}
		if repos = sortedUnique(repos); !global && len(repos) == 1 {
			suggestion.ScopeKind, suggestion.RepoKey = "repository", repos[0]
		}
		suggestion.Reason = fmt.Sprintf("These %d rules have similar directives: merge them or keep them separate.", len(ids))
		if sameKey {
			suggestion.Reason = fmt.Sprintf("These %d rules have the same directive: merge them or keep them separate.", len(ids))
		}
		result = append(result, newSuggestion("duplicate", ids, suggestion))
	}
	return result
}

// retainOrder ranks the rule a merge should keep first: one with a guard,
// then the most explicit evidence, the most observations, the newest.
func retainOrder(a, b InventoryRule) int {
	guarded := func(item InventoryRule) int { return min(len(item.GuardIDs), 1) }
	return cmp.Or(
		cmp.Compare(guarded(b), guarded(a)),
		cmp.Compare(b.Explicit, a.Explicit),
		cmp.Compare(b.Observations, a.Observations),
		strings.Compare(b.UpdatedAt, a.UpdatedAt),
		strings.Compare(a.ID, b.ID),
	)
}

// strippedDirectiveKey is directiveKey without quotes and punctuation, so
// "Never stage plan files." and "never stage `plan` files" match.
func strippedDirectiveKey(r rule) string {
	return normalize(strings.Map(func(c rune) rune {
		if unicode.IsPunct(c) || c == '`' {
			return -1
		}
		return c
	}, directiveKey(r)))
}

// jaccard is |a∩b| / |a∪b| for sorted unique token sets; two empty sets are
// not similar. It runs for every pair of rules, so it does not allocate.
func jaccard(a, b []string) float64 {
	shared := 0
	for i, j := 0, 0; i < len(a) && j < len(b); {
		switch {
		case a[i] < b[j]:
			i++
		case a[i] > b[j]:
			j++
		default:
			shared, i, j = shared+1, i+1, j+1
		}
	}
	union := len(a) + len(b) - shared
	if union == 0 {
		return 0
	}
	return float64(shared) / float64(union)
}

// hasSimilarTokens is whether a and b are similar enough for a duplicate.
// Lists whose lengths alone rule that out are not compared.
func hasSimilarTokens(a, b []string) bool {
	most := float64(min(len(a), len(b))) / float64(max(len(a), len(b), 1))
	return most >= duplicateSimilarity && jaccard(a, b) >= duplicateSimilarity
}

// connectedGroups splits 0..n-1 into the connected components of linked,
// each in index order, ordered by their first index.
func connectedGroups(n int, linked func(i, j int) bool) [][]int {
	seen := make([]bool, n)
	groups := [][]int{}
	for start := range n {
		if seen[start] {
			continue
		}
		seen[start] = true
		group := []int{start}
		for next := 0; next < len(group); next++ {
			for j := range n {
				if !seen[j] && linked(group[next], j) {
					seen[j] = true
					group = append(group, j)
				}
			}
		}
		slices.Sort(group)
		groups = append(groups, group)
	}
	return groups
}
