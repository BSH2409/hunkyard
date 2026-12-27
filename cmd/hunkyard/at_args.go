package main

import (
	"os"
	"strings"
)

// Claude Code's "@" autocomplete (and similar pickers) produce
// `hunkyard @path/to/file.md`, but the literal "@path/to/file.md" is not a real
// file. A file genuinely named "@foo" is preserved because the literal-exists
// check runs first.
func resolveAtPrefixedArgs(args []string) []string {
	out := make([]string, len(args))
	for i, arg := range args {
		out[i] = arg
		if len(arg) < 2 || !strings.HasPrefix(arg, "@") {
			continue
		}
		if _, err := os.Stat(arg); err == nil {
			continue
		}
		stripped := arg[1:]
		if _, err := os.Stat(stripped); err == nil {
			out[i] = stripped
		}
	}
	return out
}
