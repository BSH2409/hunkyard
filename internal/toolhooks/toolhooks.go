// Package toolhooks is what hunkyard _tools-hook and the tools behind it exchange
// about one event of a Claude Code or Codex session.
package toolhooks

import (
	"encoding/json"

	"github.com/BSH2409/hunkyard/internal/shellscript"
	"github.com/BSH2409/hunkyard/internal/tools"
)

const (
	PreToolUse  = "PreToolUse"
	PostToolUse = "PostToolUse"
	Stop        = "Stop"
)

// Call uses the field names both hosts send on standard input.
type Call struct {
	Host      tools.Host      `json:"-"`
	Event     string          `json:"-"`
	Session   string          `json:"session_id"`
	Cwd       string          `json:"cwd"`
	Tool      string          `json:"tool_name"`
	Input     json.RawMessage `json:"tool_input"`
	ToolUseID string          `json:"tool_use_id"`
	// IsContinued is set on the Stop of a turn that a Stop hook kept going.
	IsContinued bool `json:"stop_hook_active"`
}

// Command is the shell command of the call, or empty for another tool.
func (c Call) Command() string {
	var input struct{ Command any }
	if json.Unmarshal(c.Input, &input) != nil {
		// Another tool's input can have a shape of its own.
		return ""
	}
	return shellscript.CommandText(input.Command)
}

// Reply is read by integrations/claude-code-tools/hooks/tool-hooks.tsx.
type Reply struct {
	Denied *Denial `json:"denied,omitempty"`
	Undo   *Undo   `json:"undo,omitempty"`
	// Continue goes back to the agent, which then keeps working.
	Continue string `json:"continue,omitempty"`
	// Notice is shown to the user.
	Notice string `json:"notice,omitempty"`
}

type Denial struct {
	// ID is what hunkyard tools allow takes. It is empty when nobody can allow the call.
	ID     string `json:"id,omitempty"`
	Reason string `json:"reason"`
}

// Undo is an entry that hunkyard undo can restore.
type Undo struct {
	ID    string `json:"id"`
	Files int    `json:"files"`
}

// Handler answers one event for one tool. home is the user's home folder.
type Handler func(home string, call Call) (Reply, error)
