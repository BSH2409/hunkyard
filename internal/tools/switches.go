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

const (
	Claude Host = "claude"
	Codex  Host = "codex"
)

const (
	CopyButton = "copy"
	Yard       = "yard"
	Statusline = "statusline"
)

type Tool struct {
	ID, Name string
	// IsOptional tools have a switch; the others are on wherever the plugin is.
	IsOptional bool
	// InCodex is what Codex users have instead.
	InCodex string
}

var Catalog = []Tool{
	{ID: CopyButton, Name: "Copy button", IsOptional: true, InCodex: "/copy"},
	{ID: Yard, Name: "Yard sidebar", InCodex: "hunkyard yard"},
	{ID: Statusline, Name: "Status line"},
}

const switchesFormat = 1

// Switches is also read by integrations/claude-code-tools/hooks/switches.ts.
type Switches struct {
	Format int             `json:"format"`
	Claude map[string]bool `json:"claude,omitempty"`
	Codex  map[string]bool `json:"codex,omitempty"`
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
	unlock, err := config.LockFile(filepath.Join(filepath.Dir(path), "locks", "tools.lock"))
	if err != nil {
		return err
	}
	defer unlock()
	switches, err := Read(path)
	if err != nil {
		return err
	}
	ofHost := &switches.Claude
	if host == Codex {
		ofHost = &switches.Codex
	}
	if *ofHost == nil {
		*ofHost = map[string]bool{}
	}
	(*ofHost)[id] = on
	data, err := json.MarshalIndent(switches, "", "  ")
	if err != nil {
		return err
	}
	return atomicfile.Replace(path, append(data, '\n'), 0o644)
}
