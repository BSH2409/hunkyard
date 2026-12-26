package preferences

import (
	"strings"

	"github.com/BSH2409/hunkyard/internal/config"
)

// longestRestatedPrompt is the length in words over which a prompt is mostly
// pasted text, which gains nothing from being restated.
const longestRestatedPrompt = 600

const restateCueText = "This is a long message. Before the first tool call, restate it for the user in a short numbered list, one line per request in the original order, then carry on without waiting. " +
	"Use the established engineering name for what the user describes in everyday words (stacking context, idempotent, characterization test), and end with one line naming the practice you will work by, such as test-driven development for a change, a failing test and root cause for a bug, or read-only comparison for research. " +
	"Keep who does what, every number, path and limit (\"not\", \"only\", \"before\"), and which parts are questions or guesses. Add no requirement: where the list and the message differ, the message wins. " +
	"Where a word can be read two ways and that changes the work, say which reading you took; ask first only when the wrong one would be hard to undo."

// restateCue asks the agent to open its answer to a long prompt with the
// requests it understood, so that the user can correct them early.
func (s *Store) restateCue(authored string, payload map[string]any) string {
	global, _, _ := config.LoadConfigFile(config.GlobalConfigPath())
	words := len(strings.Fields(authored))
	if global.RestatePromptWords <= 0 || words < global.RestatePromptWords || words > longestRestatedPrompt || s.isScriptedPrompt(payload) {
		return ""
	}
	return restateCueText
}
