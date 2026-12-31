package preferences

import (
	"math"
	"slices"

	"github.com/BSH2409/hunkyard/internal/vectors"
)

// The sources offer the rules that rule learning chooses from. The prompt log
// and the trained model keep these names.
const (
	sourceMatched        = "matched"         // the prompt's words, whatever the token budget
	sourceRequestPattern = "request-pattern" // the request type its wording shows
	sourceRequestModel   = "request-model"   // the request type a model gives it
	sourcePackMatch      = "pack-match"      // the prompt's words, prompt-tier pack rules included
	sourceNearestRules   = "nearest-rules"   // rules close to the prompt in meaning
	sourceNearestPrompts = "nearest-prompts" // the request type of the labelled prompts closest to it
)

// ruleSources fixes the order of the model's features and of the names in a
// vote key.
var ruleSources = []string{sourceMatched, sourceRequestPattern, sourceRequestModel, sourcePackMatch, sourceNearestRules, sourceNearestPrompts}

// restoredRules keys, beside the sources, the rules sent again after a
// compaction the host did not announce: judged with the offered rules, though
// no source chose them for the prompt.
const restoredRules = "restored"

type promptRequest struct {
	repo, authored, reply string
	// query is empty for a trivial prompt, which matches no rules.
	query    string
	state    sessionState
	options  selectionOptions
	rules    []rule
	restored []rule
}

func (request promptRequest) isHeld(r rule) bool {
	return request.options.held != nil && request.options.held(r)
}

func (request promptRequest) heldIDs() []string {
	return idsOf(slices.DeleteFunc(slices.Clone(request.rules), func(r rule) bool { return !request.isHeld(r) }))
}

// offerRules asks every source for the rules it would send with the prompt,
// and returns them by source with the request type the model source used.
func (s *Store) offerRules(request promptRequest) (offered map[string][]string, requestType string) {
	state, options := request.state.withoutStanding(), request.options
	if options.held != nil {
		options.held = state.isPresent
	}
	absent := func(rules []rule) []string {
		if options.held != nil {
			rules = absentRules(rules, state)
		}
		return idsOf(rules)
	}
	ofType := func(kind string) []string { return absent(rulesForRequestType(request.rules, kind, request.repo)) }

	pattern, _ := classifyRequest(request.authored, request.reply)
	requestType = s.requestTypeOf(request.repo, request.authored, request.reply)
	offered = map[string][]string{sourceRequestPattern: ofType(pattern), sourceRequestModel: ofType(requestType)}
	if request.query != "" {
		unlimited := request
		unlimited.options.budget = math.MaxInt
		offered[sourceMatched] = matchPrompt(unlimited).RuleIDs
		offered[sourcePackMatch] = selectPersona(withoutEditRules(request.rules, options.placed), request.query, request.repo, options).RuleIDs
	}
	if query := vectors.Encode(request.authored); query != nil {
		offered[sourceNearestRules] = idsOf(s.nearestRules(request, options, query))
		kind := nearestPromptsType(s.labelledPromptVectors(learningProjectKey(request.repo)), query)
		offered[sourceNearestPrompts] = ofType(kind)
	}
	if len(request.restored) > 0 {
		offered[restoredRules] = idsOf(request.restored)
	}
	return offered, requestType
}
