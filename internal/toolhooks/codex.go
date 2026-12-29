package toolhooks

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
)

const codexEditTool = "apply_patch"

var patchedFile = regexp.MustCompile(`(?m)^\*\*\* (?:Add|Update|Delete) File: (.+?)\s*$`)

// FromCodex gives a Codex call the shape of a Claude Code one. A shell command
// already has it. A patch becomes an Edit of the first file it names.
func FromCodex(call Call) (Call, error) {
	if call.Tool != codexEditTool {
		return call, nil
	}
	var input struct {
		Patch string `json:"command"`
	}
	if err := json.Unmarshal(call.Input, &input); err != nil {
		return call, fmt.Errorf("reading the patch: %w", err)
	}
	edit := map[string]string{}
	if file := patchedFile.FindStringSubmatch(input.Patch); file != nil {
		edit["file_path"] = file[1]
		if !filepath.IsAbs(file[1]) {
			edit["file_path"] = filepath.Join(call.Cwd, file[1])
		}
	}
	var err error
	call.Tool = "Edit"
	call.Input, err = json.Marshal(edit)
	return call, err
}

// ForCodex is the reply in the hook output format of Codex.
func (r Reply) ForCodex(event string) map[string]any {
	output := map[string]any{}
	if r.Denied != nil && event == PreToolUse {
		reason := r.Denied.Reason
		if r.Denied.ID != "" {
			reason += "\nStop here and let the user decide; do not try another way. Only they can allow it once, by typing: ! hunkyard tools allow " + r.Denied.ID
		}
		output["hookSpecificOutput"] = map[string]any{"hookEventName": event, "permissionDecision": "deny", "permissionDecisionReason": reason}
	}
	if r.Continue != "" && event == Stop {
		output["decision"], output["reason"] = "block", r.Continue
	}
	var shown []string
	if r.Notice != "" {
		shown = append(shown, r.Notice)
	}
	if r.Undo != nil {
		files := "1 file"
		if r.Undo.Files != 1 {
			files = fmt.Sprintf("%d files", r.Undo.Files)
		}
		shown = append(shown, files+" changed. To undo: hunkyard undo "+r.Undo.ID)
	}
	if len(shown) > 0 {
		output["systemMessage"] = strings.Join(shown, "\n")
	}
	return output
}
