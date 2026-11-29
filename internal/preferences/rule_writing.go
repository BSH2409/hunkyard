package preferences

import (
	_ "embed"
	"strings"
)

// ruleWriting is the convention every stored rule's wording follows,
// whoever writes it. This asset is its one source: `go generate ./...`
// copies it into the polish skill's references.
//
//go:embed assets/rule-writing.md
var ruleWriting string

// exampleGuidance tells a model what a rule's stored example is and when
// to propose one.
const exampleGuidance = "A rule stores at most one example, the prefer and avoid pair above, and agents read it under the directive. Propose one only when the pattern is easier to show than to say; otherwise propose none, and most rules need none. A rule's current example, when it has one, is listed with the rule below. What the developer said stays as it was said: it is evidence, never the example."

// ruleWritingSection is the convention as a section of a prompt, its
// headings one level down under the prompt's own title, then when to
// propose an example.
func ruleWritingSection() string {
	return ruleWritingConvention() + "\n" + exampleGuidance + "\n"
}

// ruleWritingConvention is the convention alone as a section of a prompt,
// for maintenance, which keeps every rule's example as it is and so is
// not told to propose one.
func ruleWritingConvention() string {
	return strings.ReplaceAll("\n"+strings.TrimSpace(ruleWriting), "\n#", "\n##")[1:] + "\n"
}
