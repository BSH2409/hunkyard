package preferences

import (
	"cmp"
	"maps"
	"slices"
	"unicode/utf8"
)

const (
	exposedCore       = "core"
	exposedStanding   = "standing"
	exposedWorkingSet = "working_set"
	exposedPrompt     = "prompt"
)

const standingRuleLimit = 25

// standingRules are the rules judged relevant to the most earlier prompts,
// most often first, which every new context gets with the core rules. An
// agent then holds them before the action they govern, whichever prompt
// leads to it. A rule for a language stays out of a repository in another.
// There are none without rule learning, before the judge's first
// verdicts, or in classic delivery.
func (s *Store) standingRules(rules []rule, repo, cwd string) []rule {
	if !ruleLearningOn() || s.deliveryMode() != deliveryRanked {
		return nil
	}
	rates := s.loadRelevanceRates()
	if rates == nil {
		return nil
	}
	languages := repositoryLanguages(cwd)
	timesRelevant := func(r rule) int { return rates.Rules[textField(r["id"])][0] }
	var standing []rule
	for _, r := range rules {
		if inScope(r, repo) && matchesLanguage(r, languages) && r["status"] == "active" && !isCoreRule(r) && timesRelevant(r) > 0 {
			standing = append(standing, r)
		}
	}
	slices.SortFunc(standing, func(a, b rule) int {
		return cmp.Or(cmp.Compare(timesRelevant(b), timesRelevant(a)), cmp.Compare(textField(a["id"]), textField(b["id"])))
	})
	return standing[:min(len(standing), standingRuleLimit)]
}

// noteContextStart records what a context starts with besides the core
// rules and returns it: the standing rules it lacks and, in a new epoch, the
// working set of the one before. The last of them are left out, and not
// recorded, when the rules' text would take more than room characters.
func (state *sessionState) noteContextStart(rules, core, standing []rule, repo string, newEpoch bool, room int) []rule {
	var kept []rule
	if newEpoch {
		kept = workingSet(slices.DeleteFunc(slices.Clone(rules), func(r rule) bool {
			return slices.ContainsFunc(standing, func(s rule) bool { return s["id"] == r["id"] })
		}), *state, repo)
	}
	standing = absentRules(standing, *state)
	sent := slices.Concat(standing, kept)
	for len(sent) > 0 && utf8.RuneCountInString(selectionText(slices.Concat(core, sent))) > room {
		sent = sent[:len(sent)-1]
	}
	standing = sent[:min(len(standing), len(sent))]
	kept = sent[len(standing):]
	state.noteExposures(core, exposedCore)
	state.noteExposures(standing, exposedStanding)
	state.noteExposures(kept, exposedWorkingSet)
	state.noteLoads(reasonsFor(idsOf(standing), "often relevant to your prompts (session start)"))
	return sent
}

// withoutStanding is the state as it would be had the context started with
// no standing rules. The sources choose from it: the judge only sees
// rules a source offers, so a standing rule they skipped would get no more
// verdicts and lose its place once the old ones expire.
func (state sessionState) withoutStanding() sessionState {
	state.Exposures = maps.Clone(state.Exposures)
	maps.DeleteFunc(state.Exposures, func(_ string, exposure ruleExposure) bool { return exposure.Via == exposedStanding })
	return state
}
