package preferences

import (
	"encoding/json"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/BSH2409/hunkyard/internal/shellscript"
	"github.com/BSH2409/hunkyard/internal/telemetry"
)

const (
	pendingEditLimit = 16
	pendingEditTTL   = 10 * time.Minute
)

func (state *sessionState) stageGradingSample(id string, sample gradingSample) {
	if state.PendingEdits == nil {
		state.PendingEdits = map[string]gradingSample{}
	}
	if _, exists := state.PendingEdits[id]; exists {
		return
	}
	if at, err := time.Parse(time.RFC3339, sample.At); err == nil {
		cutoff := at.Add(-pendingEditTTL).Format(time.RFC3339)
		for key, pending := range state.PendingEdits {
			if pending.At < cutoff {
				delete(state.PendingEdits, key)
			}
		}
	}
	if len(state.PendingEdits) >= pendingEditLimit {
		oldest := ""
		for key, pending := range state.PendingEdits {
			if oldest == "" || pending.At < state.PendingEdits[oldest].At {
				oldest = key
			}
		}
		delete(state.PendingEdits, oldest)
	}
	sample.Text = ""
	state.PendingEdits[id] = sample
}

func (s *Store) finishGradingSample(session, outcome string, payload map[string]any) {
	toolUseID := textField(payload["tool_use_id"])
	if session == "" || toolUseID == "" {
		return
	}
	id := digest(toolUseID)
	if _, exists := s.loadSession(session).PendingEdits[id]; !exists {
		return
	}
	if _, err := s.loadStoreFormat(); err != nil {
		return
	}
	var sample gradingSample
	var found bool
	if err := s.updateSession(session, func(state *sessionState) {
		sample, found = state.PendingEdits[id]
		delete(state.PendingEdits, id)
	}); err != nil || !found || outcome != "succeeded" {
		return
	}
	at, err := time.Parse(time.RFC3339, sample.At)
	if err != nil || s.config.Clock().Sub(at) > pendingEditTTL {
		return
	}
	input := record(payload["tool_input"])
	paths := editedPaths(textField(payload["tool_name"]), input)
	if len(paths) == 0 || editedFileFor(paths[0], textField(payload["cwd"])).name != sample.Path {
		return
	}
	sample.Text = editedText(input)
	if confirmed, ok := s.prepareGradingSample(sample, 0); ok {
		s.queueGradingSample(confirmed)
	}
}

var shellTools = map[string]bool{"Bash": true, "shell": true, "exec_command": true}

var verificationCommand = regexp.MustCompile(`^(?:go\s+(?:test|vet)|(?:npm|pnpm|yarn|bun)\s+(?:test|run\s+(?:test[\w:-]*|lint[\w:-]*|typecheck))|(?:python3?\s+-m\s+)?pytest|cargo\s+(?:test|check|clippy)|(?:bundle\s+exec\s+)?rspec|make\s+(?:test[\w-]*|lint[\w-]*)|golangci-lint\s+run)(?:\s|$)`)

func (s *Store) postToolUseHook(event string, payload map[string]any, output io.Writer) {
	response := map[string]any{}
	defer func() { _ = json.NewEncoder(output).Encode(response) }()
	if len(payload) == 0 || os.Getenv("LEARN_PREFERENCES_MAINTENANCE") == "1" {
		return
	}
	s.announceCommand(response, event, payload)
	tool := textField(payload["tool_name"])
	if shellTools[tool] {
		command := shellscript.CommandText(record(payload["tool_input"])["command"])
		s.recordUnreadPushes(event, payload, command)
		s.notePushedBranch(event, payload, command)
	}
	category := ""
	switch {
	case editTools[tool]:
		category = "edit"
	case telemetry.Enabled() && shellTools[tool]:
		command := strings.TrimSpace(shellscript.CommandText(record(payload["tool_input"])["command"]))
		if !strings.ContainsAny(command, "|;&\n\r") && verificationCommand.MatchString(command) {
			category = "verification"
		}
	}
	if category == "" {
		return
	}
	outcome := toolOutcome(s.hostKind, event, tool, payload)
	session := hookContextID(payload)
	if category == "edit" {
		s.finishGradingSample(session, outcome, payload)
	}
	if telemetry.Enabled() {
		s.traceIdentity(session, "")
		fields := map[string]any{"category": category, "outcome": outcome}
		if milliseconds, ok := integer(payload["duration_ms"]); ok && milliseconds >= 0 {
			fields["duration_ms"] = milliseconds
		}
		telemetry.Record("tool_result", fields)
	}
}

// toolOutput is what a shell call printed: Codex sends it as text, Claude
// Code as a record.
func toolOutput(payload map[string]any) string {
	return textField(payload["tool_response"]) + textField(record(payload["tool_response"])["stdout"])
}

func toolOutcome(host, event, tool string, payload map[string]any) string {
	if event == "PostToolUseFailure" {
		if payload["is_interrupt"] == true {
			return "cancelled"
		}
		return "failed"
	}
	if host == "claude" {
		return "succeeded"
	}
	if host != "codex" {
		return "unknown"
	}
	return codexToolOutcome(tool, payload["tool_response"])
}

func codexToolOutcome(tool string, response any) string {
	if status, ok := integer(record(response)["exit_code"]); ok {
		return exitOutcome(status)
	}
	text := textField(response)
	first, rest, _ := strings.Cut(text, "\n")
	if statusText, ok := strings.CutPrefix(first, "Exit code: "); ok && strings.HasPrefix(rest, "Wall time: ") {
		if status, err := strconv.Atoi(strings.TrimSpace(statusText)); err == nil {
			return exitOutcome(status)
		}
	}
	if tool == "apply_patch" {
		if strings.HasPrefix(text, "Success. Updated the following files:") {
			return "succeeded"
		}
		return "unknown"
	}
	if !strings.HasPrefix(first, "Chunk ID: ") || !strings.HasPrefix(rest, "Wall time: ") {
		return "unknown"
	}
	for line := range strings.SplitSeq(text, "\n") {
		if line == "Output:" || line == "Final output:" {
			break
		}
		if rest, ok := strings.CutPrefix(line, "Process exited with code "); ok {
			if status, err := strconv.Atoi(strings.TrimSpace(rest)); err == nil {
				return exitOutcome(status)
			}
			break
		}
	}
	return "unknown"
}

func exitOutcome(status int) string {
	if status == 0 {
		return "succeeded"
	}
	return "failed"
}
