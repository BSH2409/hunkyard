package preferences

import (
	"slices"

	"github.com/BSH2409/hunkyard/internal/telemetry"
)

// What chose the rules sent with a prompt.
const (
	choiceScored     = "scored"     // by the learned model
	choiceNoModel    = "no_model"   // too few judged prompts to have a model
	choiceUnscorable = "unscorable" // the model could not score this prompt
)

// learnedChoice is the rules rule learning sends with a prompt, and why. Once
// the model has scored them, rules that match the prompt are among them.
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

// record logs how a prompt's rules were chosen, and from how many.
func (choice learnedChoice) record(rules []rule) {
	if !telemetry.Enabled() {
		return
	}
	own := 0
	for _, r := range rules {
		if !importedDefault(r) {
			own++
		}
	}
	telemetry.Record("prompt_choice", map[string]any{
		"choice": choice.how, "judged_prompts": choice.judgedPrompts,
		"own_rules": own, "pack_rules": len(rules) - own,
	})
}
