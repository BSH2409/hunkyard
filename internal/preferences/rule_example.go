package preferences

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

const MaxExampleRunes = 160

type RuleExample struct {
	Prefer string `json:"prefer"`
	Avoid  string `json:"avoid"`
}

func (e RuleExample) String() string {
	if e.IsRemoval() {
		return "no example"
	}
	return "prefer " + e.Prefer + " / avoid " + e.Avoid
}

func (e RuleExample) IsRemoval() bool { return e.Prefer == "" && e.Avoid == "" }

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

func exampleDropNote(err error) string {
	why := []rune(err.Error())
	if len(why) > 0 {
		why[0] = unicode.ToLower(why[0])
	}
	return "example dropped: " + string(why)
}

func ruleExampleOf(r rule) *RuleExample {
	stored := record(r["example"])
	if stored == nil {
		return nil
	}
	return &RuleExample{Prefer: textField(stored["prefer"]), Avoid: textField(stored["avoid"])}
}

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

func writeRuleExample(prompt *strings.Builder, example *RuleExample) {
	if example == nil {
		prompt.WriteString("Example: none\n")
		return
	}
	fmt.Fprintf(prompt, "Example prefer: %s\nExample avoid: %s\n", example.Prefer, example.Avoid)
}
