package preferences

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// MaxExampleRunes is the most characters one side of an example may have.
const MaxExampleRunes = 160

// RuleExample is a rule's example in the rule-writing convention's sense:
// the smallest snippet that follows the rule and the same thing done the
// way the rule replaces. As a change to a rule, a nil *RuleExample leaves
// the rule's example as it is, an empty one (both sides "") removes it,
// and any other sets it.
type RuleExample struct {
	Prefer string `json:"prefer"`
	Avoid  string `json:"avoid"`
}

// String is "prefer X / avoid Y", or "no example" for a removal.
func (e RuleExample) String() string {
	if e.IsRemoval() {
		return "no example"
	}
	return "prefer " + e.Prefer + " / avoid " + e.Avoid
}

// IsRemoval reports whether e, given as a change, removes the example.
func (e RuleExample) IsRemoval() bool { return e.Prefer == "" && e.Avoid == "" }

// checkExample returns e with each side normalized, or a refusal whose
// sentence names the problem. It is the one check of an example: the
// rule schema, the curation operations and the auto resolve and polish
// parsers all use it.
func checkExample(e RuleExample, ruleID string) (RuleExample, error) {
	refuse := func(format string, args ...any) error {
		return &CurationError{Code: "invalid_example", Message: fmt.Sprintf(format, args...), RuleID: ruleID}
	}
	for _, side := range []struct {
		name string
		text *string
	}{{"prefer", &e.Prefer}, {"avoid", &e.Avoid}} {
		if strings.ContainsAny(*side.text, "\r\n") {
			return RuleExample{}, refuse("The %s side of the example must be one line.", side.name)
		}
		text := normalize(*side.text)
		switch length := utf8.RuneCountInString(text); {
		case length == 0:
			return RuleExample{}, refuse("The %s side of the example is empty: an example needs both sides.", side.name)
		case length > MaxExampleRunes:
			return RuleExample{}, refuse("The %s side of the example is %d characters; the most is %d.", side.name, length, MaxExampleRunes)
		}
		if privacy := sanitize(text); !privacy.Accepted || privacy.Excerpt != text {
			return RuleExample{}, refuse("The %s side of the example has private details such as a secret, a URL or an email address.", side.name)
		}
		*side.text = text
	}
	return e, nil
}

// checkedExampleChange checks a change to a rule's example: nil and a
// removal pass as they are, anything else must be a valid example.
func checkedExampleChange(change *RuleExample, ruleID string) (*RuleExample, error) {
	if change == nil || change.IsRemoval() {
		return change, nil
	}
	checked, err := checkExample(*change, ruleID)
	if err != nil {
		return nil, err
	}
	return &checked, nil
}

// exampleDropNote is the pane's note for an example a model proposed that
// the Yard dropped: "example dropped: " and why, from a lower-case word.
func exampleDropNote(err error) string {
	why := []rune(err.Error())
	if len(why) > 0 {
		why[0] = unicode.ToLower(why[0])
	}
	return "example dropped: " + string(why)
}

// ruleExampleOf is the example r stores, or nil.
func ruleExampleOf(r rule) *RuleExample {
	stored := record(r["example"])
	if stored == nil {
		return nil
	}
	return &RuleExample{Prefer: textField(stored["prefer"]), Avoid: textField(stored["avoid"])}
}

// applyExampleChange gives r the change's example: nil leaves r as it is,
// a removal deletes its example. It reports whether r changed.
func applyExampleChange(r rule, change *RuleExample) bool {
	if change == nil {
		return false
	}
	before := ruleExampleOf(r)
	if change.IsRemoval() {
		delete(r, "example")
		return before != nil
	}
	r["example"] = map[string]any{"prefer": change.Prefer, "avoid": change.Avoid}
	return before == nil || *before != *change
}

// validateStoredExample checks the example field of a stored rule.
func validateStoredExample(value any) error {
	stored, ok := value.(map[string]any)
	if !ok {
		return invalidRecord("example must be a hash")
	}
	if err := exactFields(stored, []string{"avoid", "prefer"}, nil); err != nil {
		return err
	}
	prefer, preferOK := stored["prefer"].(string)
	avoid, avoidOK := stored["avoid"].(string)
	if !preferOK || !avoidOK {
		return invalidRecord("example sides must be text")
	}
	example := RuleExample{Prefer: prefer, Avoid: avoid}
	if checked, err := checkExample(example, ""); err != nil || checked != example {
		return invalidRecord("example must be one sanitized line of at most 160 characters per side")
	}
	return nil
}

// settleProposedExample checks the example a model proposed, against
// current, the rule's example (nil for a new rule). An invalid example is
// dropped and the advice says why; one that changes nothing is dropped
// quietly. It reports whether the advice still changes the example.
func settleProposedExample(advice *Advice, current *RuleExample) bool {
	switch {
	case advice.Example == nil:
		return false
	case advice.Example.IsRemoval():
		if current == nil {
			advice.Example = nil
		}
		return current != nil
	}
	checked, err := checkExample(*advice.Example, advice.RuleID)
	switch {
	case err != nil:
		advice.Example, advice.ExampleDropped = nil, exampleDropNote(err)
	case current != nil && *current == checked:
		advice.Example = nil
	default:
		advice.Example = &checked
	}
	return advice.Example != nil
}

// writeRuleExample lists a rule's example in a prompt, or that it has none.
func writeRuleExample(prompt *strings.Builder, example *RuleExample) {
	if example == nil {
		prompt.WriteString("Example: none\n")
		return
	}
	fmt.Fprintf(prompt, "Example prefer: %s\nExample avoid: %s\n", example.Prefer, example.Avoid)
}
