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

// examplesNotStored keeps a model from answering with the convention's
// prefer and avoid pair before a rule can store one.
const examplesNotStored = "Rules do not store a prefer and avoid example yet: write directives only, and leave what the developer said as it is."

// ruleWritingSection is the convention as a section of a prompt: its
// headings one level down, under the prompt's own title.
func ruleWritingSection() string {
	return strings.ReplaceAll("\n"+strings.TrimSpace(ruleWriting), "\n#", "\n##")[1:] + "\n\n" + examplesNotStored + "\n"
}
