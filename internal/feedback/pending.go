package feedback

import (
	"encoding/json"
	"os"
	"regexp"
	"strings"
)

// PendingInstruction tells an agent that was handed a pending wait what to do
// next. Each wait an agent repeats costs it a model call over its whole
// context, so the cheap path is one waiter that the host runs in the
// background until it returns.
const PendingInstruction = "Feedback is not published yet. Run next_command once as a background task and wait for that task to finish: it keeps waiting and returns when the reviewer publishes. Do not poll, sleep, loop or repeat bounded waits; every repeated wait costs a model call."

var plainShellWord = regexp.MustCompile(`^[A-Za-z0-9:_.@/-]+$`)

// AwaitCommand is the command that waits for the review's published feedback.
// It carries the caller's explicit owner, so the next wait authenticates as
// the same agent session.
func AwaitCommand(reviewID string) string {
	command := "hunkyard feedback await --session " + reviewID + " --json"
	owner := os.Getenv("HUNKYARD_OWNER_ID")
	if owner == "" {
		return command
	}
	if !plainShellWord.MatchString(owner) {
		owner = "'" + strings.ReplaceAll(owner, "'", `'"'"'`) + "'"
	}
	return "HUNKYARD_OWNER_ID=" + owner + " " + command
}

// PendingResult adds next_command and instruction to a pending wait result
// and returns any other result unchanged.
func PendingResult(content []byte, reviewID string) []byte {
	var fields map[string]json.RawMessage
	if json.Unmarshal(content, &fields) != nil {
		return content
	}
	var status string
	if json.Unmarshal(fields["status"], &status) != nil || status != "pending" {
		return content
	}
	fields["next_command"], _ = json.Marshal(AwaitCommand(reviewID))
	fields["instruction"], _ = json.Marshal(PendingInstruction)
	encoded, err := json.Marshal(fields)
	if err != nil {
		return content
	}
	return encoded
}
