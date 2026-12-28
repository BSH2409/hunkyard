package preferences

import (
	"cmp"
	"maps"
	"slices"
	"unicode/utf8"

	"github.com/BSH2409/hunkyard/internal/config"
)

const exposedStanding = "standing"

// standingRules are the rules judged relevant to the most earlier prompts,
// most often first, which every new context gets with the core rules. An
// agent then holds them before the action they govern, whichever prompt
// leads to it. The preferences_standing_rules setting says how many, or rule
// learning when it is unset; there are none before the judge's first verdicts, and in classic delivery.
func (s *Store) standingRules(rules []rule, repo string) []rule {
	global, _, _ := config.LoadConfigFile(config.GlobalConfigPath())
	if global.StandingRules() <= 0 || s.deliveryMode() != deliveryRanked {
		return nil
	}
	model := s.loadRerankModel()
	if model == nil {
		return nil
	}
	timesRelevant := func(r rule) int { return model.Rules[textField(r["id"])][0] }
	var standing []rule
	for _, r := range rules {
		if inScope(r, repo) && r["status"] == "active" && !isCoreRule(r) && timesRelevant(r) > 0 {
			standing = append(standing, r)
		}
	}
	slices.SortFunc(standing, func(a, b rule) int {
		return cmp.Or(cmp.Compare(timesRelevant(b), timesRelevant(a)), cmp.Compare(textField(a["id"]), textField(b["id"])))
	})
	return standing[:min(len(standing), global.StandingRules())]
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
	state.noteExposures(core, "core")
	state.noteExposures(standing, exposedStanding)
	state.noteExposures(kept, "working_set")
	state.noteLoads(reasonsFor(idsOf(standing), "often relevant to your prompts (session start)"))
	return sent
}

// withoutStanding is the state as it would be had the context started with
// no standing rules. The shadow arms choose from it: the judge only sees
// rules an arm picks, so a standing rule the arms skipped would get no more
// verdicts and lose its place once the old ones expire.
func (state sessionState) withoutStanding() sessionState {
	state.Exposures = maps.Clone(state.Exposures)
	maps.DeleteFunc(state.Exposures, func(_ string, exposure ruleExposure) bool { return exposure.Via == exposedStanding })
	return state
}
