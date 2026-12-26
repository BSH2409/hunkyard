package feedback

import "regexp"

// PendingInstruction tells an agent that was handed a pending wait what to do
// next. Each wait an agent repeats costs it a model call over its whole
// context, so the cheap path is one waiter that the host runs in the
// background until it returns.
const PendingInstruction = "Feedback is not published yet. Run next_command once as a background task and wait for that task to finish: it keeps waiting and returns when the reviewer publishes. Do not poll, sleep, loop or repeat bounded waits; every repeated wait costs a model call."

var plainShellWord = regexp.MustCompile(`^[A-Za-z0-9:_.@/-]+$`)

// AwaitCommand is the command that waits for the review's published feedback.
func AwaitCommand(reviewID string) string {
	return withOwner("hunkyard feedback await --session " + reviewID + " --json")
}
