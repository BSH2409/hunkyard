package preferences

import (
	_ "embed"
	"strings"
)

// This asset is the convention's one source: `go generate ./...` copies it
// into the polish skill's references.
//
//go:embed assets/rule-writing.md
var ruleWriting string

const exampleGuidance = "A rule stores at most one example, the prefer and avoid pair above, and agents read it under the directive. Propose one only when the pattern is easier to show than to say; otherwise propose none, and most rules need none. A rule's current example, when it has one, is listed with the rule below. What the developer said stays as it was said: it is evidence, never the example."

func ruleWritingSection() string {
	return ruleWritingConvention() + "\n" + exampleGuidance + "\n"
}

// Maintenance keeps every rule's example as it is and so is not told to
// propose one.
func ruleWritingConvention() string {
	return strings.ReplaceAll("\n"+strings.TrimSpace(ruleWriting), "\n#", "\n##")[1:] + "\n"
}
