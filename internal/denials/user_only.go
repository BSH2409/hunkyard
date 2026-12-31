package denials

import (
	"path"
	"slices"
	"strings"

	"github.com/BSH2409/hunkyard/internal/shellscript"
	"github.com/BSH2409/hunkyard/internal/toolhooks"
	"github.com/BSH2409/hunkyard/internal/tools"
)

// RefuseUserOnly has no ID: nobody can allow an agent to allow itself.
func RefuseUserOnly() toolhooks.Reply {
	return toolhooks.Reply{Denied: &toolhooks.Denial{Reason: "only the user can allow a blocked call, switch a guard off, or change the options of a tool"}}
}

// IsUserOnly finds the hunkyard tools commands an agent may not run. The program's
// name is not checked: it can be a path, a copy or behind a wrapper.
func IsUserOnly(commands []shellscript.Command) bool {
	return slices.ContainsFunc(commands, func(run shellscript.Command) bool {
		words := shellscript.ExpandAlternatives(run.Words)
		if words[0] == "eval" {
			return IsUserOnly(shellscript.Read(strings.Join(words[1:], " ")))
		}
		at := slices.Index(words, "tools")
		if at < 0 {
			return false
		}
		operands := slices.DeleteFunc(slices.Clone(words[at+1:]), func(word string) bool { return strings.HasPrefix(word, "-") })
		if slices.Contains(operands, "on") && slices.Contains(operands, tools.ReviewRequests) || slices.Contains(operands, "reviews") && slices.Contains(words, "--clear") {
			return true
		}
		namesGuard := slices.Contains(operands, tools.CommandGuard) || slices.Contains(operands, tools.SecretGuard)
		if at > 0 && len(words) > at+2 && slices.Contains([]string{"set", tools.TurnTests, tools.Notify}, words[at+1]) {
			// Only here the name counts: "tools set", "tools tests" and the like are folders in many commands.
			return strings.HasPrefix(path.Base(words[at-1]), "hunkyard") || strings.Contains(words[at-1], shellscript.Unresolved)
		}
		return slices.Contains(operands, "allow") || namesGuard && slices.Contains(operands, "off")
	})
}
