package preferences

import "slices"

// learnedChoice is the rules sent with a prompt besides the matching ones,
// and why.
type learnedChoice struct {
	rules         []rule
	reason        string
	how           string
	judgedPrompts int
	requestType   string
	offered       map[string][]string
}

// chooseRules picks the rules the learned model scores relevant to a prompt.
// Without a model, or for a prompt it cannot score, it picks the rules of the
// prompt's request type.
func (s *Store) chooseRules(request promptRequest) learnedChoice {
	offered, requestType := s.offerRules(request)
	choice := learnedChoice{how: choiceNoModel, reason: "request type " + requestType, requestType: requestType, offered: offered}
	chosen := offered[sourceRequestModel]
	if model := s.loadLearnedModel(); model != nil {
		choice.how, choice.judgedPrompts = choiceUnscorable, model.Rates.Prompts
		if picked, scorable := model.pick(offered, requestType, request.authored, request.rules, request.heldIDs()); scorable {
			chosen, choice.how, choice.reason = picked, choiceScored, "scored relevant to your prompt"
		}
	}
	choice.rules = slices.DeleteFunc(slices.Clone(request.rules), func(r rule) bool {
		id := textField(r["id"])
		matched := slices.Contains(offered[sourceMatched], id)
		return !slices.Contains(chosen, id) || request.isHeld(r) || matched && (choice.how != choiceScored || isCoreRule(r))
	})
	return choice
}

func (request promptRequest) isHeld(r rule) bool {
	return request.options.held != nil && request.options.held(r)
}

func (request promptRequest) heldIDs() []string {
	return idsOf(slices.DeleteFunc(slices.Clone(request.rules), func(r rule) bool { return !request.isHeld(r) }))
}
