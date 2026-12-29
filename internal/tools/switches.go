// Package tools holds the tools Hunkyard adds to Claude Code and Codex, and
// which of the optional ones are on.
package tools

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/BSH2409/hunkyard/internal/atomicfile"
	"github.com/BSH2409/hunkyard/internal/config"
)

type Host string

func (h Host) IsKnown() bool { return h == Claude || h == Codex }

func (h Host) Name() string {
	if h == Codex {
		return "Codex"
	}
	return "Claude Code"
}

const (
	Claude Host = "claude"
	Codex  Host = "codex"
)

const (
	CopyButton   = "copy"
	Usage        = "usage"
	Undo         = "undo"
	CommandGuard = "command-guard"
	SecretGuard  = "secret-guard"
	Handoff      = "handoff"
	TurnTests    = "tests"
	Notify       = "notify"
	Yard         = "yard"
	Statusline   = "statusline"
)

type Tool struct {
	ID, Name string
	// IsOptional tools have a switch in Claude Code; the others are on wherever the
	// plugin is.
	IsOptional bool
	// IsOptionalInCodex tools are in the Codex plugin too, each with a switch.
	IsOptionalInCodex bool
	// InCodex is what Codex users have instead.
	InCodex string
}

var Catalog = []Tool{
	{ID: CopyButton, Name: "Copy button", IsOptional: true, InCodex: "/copy"},
	{ID: Usage, Name: "Usage in the status line", IsOptional: true, InCodex: "/statusline"},
	{ID: Undo, Name: "Undo for commands", IsOptional: true, IsOptionalInCodex: true},
	{ID: CommandGuard, Name: "Command guard", IsOptional: true, IsOptionalInCodex: true},
	{ID: SecretGuard, Name: "Secret guard", IsOptional: true, IsOptionalInCodex: true},
	{ID: Handoff, Name: "Handoff", IsOptional: true, InCodex: "hunkyard handoff"},
	{ID: TurnTests, Name: "Tests after edits", IsOptional: true, IsOptionalInCodex: true},
	{ID: Notify, Name: "Notify", IsOptional: true},
	{ID: Yard, Name: "Yard sidebar", InCodex: "hunkyard yard"},
	{ID: Statusline, Name: "Status line"},
}

const switchesFormat = 1

// Switches is also read by integrations/claude-code-tools/hooks/switches.ts.
type Switches struct {
	Format int             `json:"format"`
	Claude map[string]bool `json:"claude,omitempty"`
	Codex  map[string]bool `json:"codex,omitempty"`
	// TestCommands holds what Tests after edits runs, by repository key.
	TestCommands map[string]string `json:"tests,omitempty"`
	// Webhook is where Notify posts. Its address holds a key.
	Webhook string `json:"webhook,omitempty"`
}

func File(home string) string { return filepath.Join(home, ".hunkyard", "tools.json") }

func (s Switches) IsOn(host Host, id string) bool {
	if host == Codex {
		return s.Codex[id]
	}
	return s.Claude[id]
}

// Read returns every optional tool off together with any error.
func Read(path string) (Switches, error) {
	off := Switches{Format: switchesFormat}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return off, nil
	}
	if err != nil {
		return off, err
	}
	var switches Switches
	if err := json.Unmarshal(data, &switches); err != nil {
		return off, fmt.Errorf("%s is not valid JSON for the tool switches: %w", path, err)
	}
	switch {
	case switches.Format > switchesFormat:
		return off, fmt.Errorf("%s was written by a newer Hunkyard; run hunkyard update", path)
	case switches.Format < switchesFormat:
		return off, fmt.Errorf("%s has no format number", path)
	}
	return switches, nil
}

func Switch(path string, host Host, id string, on bool) error {
	return change(path, func(switches *Switches) {
		ofHost := &switches.Claude
		if host == Codex {
			ofHost = &switches.Codex
		}
		if *ofHost == nil {
			*ofHost = map[string]bool{}
		}
		(*ofHost)[id] = on
	})
}

// SetTestCommand removes the repository's command when command is empty.
func SetTestCommand(path, repositoryKey, command string) error {
	return change(path, func(switches *Switches) {
		if command == "" {
			delete(switches.TestCommands, repositoryKey)
			return
		}
		if switches.TestCommands == nil {
			switches.TestCommands = map[string]string{}
		}
		switches.TestCommands[repositoryKey] = command
	})
}

// SetWebhook removes the webhook when address is empty.
func SetWebhook(path, address string) error {
	return change(path, func(switches *Switches) { switches.Webhook = address })
}

func change(path string, apply func(*Switches)) error {
	unlock, err := config.LockFile(filepath.Join(filepath.Dir(path), "locks", "tools.lock"))
	if err != nil {
		return err
	}
	defer unlock()
	switches, err := Read(path)
	if err != nil {
		return err
	}
	apply(&switches)
	data, err := json.MarshalIndent(switches, "", "  ")
	if err != nil {
		return err
	}
	// A test command can hold a token, and the webhook does.
	return atomicfile.Replace(path, append(data, '\n'), 0o600)
}
