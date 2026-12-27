package feedback

import "regexp"

// Each wait an agent repeats costs it a model call over its whole
// context, so the cheap path is one waiter that the host runs in the
// background until it returns.
const PendingInstruction = "Feedback is not published yet. Run next_command once as a background task and wait for that task to finish: it keeps waiting and returns when the reviewer publishes. Do not poll, sleep, loop or repeat bounded waits; every repeated wait costs a model call."

var plainShellWord = regexp.MustCompile(`^[A-Za-z0-9:_.@/-]+$`)

func AwaitCommand(reviewID string) string {
	return withOwner("hunkyard feedback await --session " + reviewID + " --json")
}
