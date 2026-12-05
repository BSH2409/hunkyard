package main

import (
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/BSH2409/hunkyard/internal/telemetry"
)

// Subcommand words that may be appended to a command name. Anything else (a
// path, a comment body, an unknown word) is user text and never recorded.
var (
	subcommandWords = map[string][]string{
		"preferences": strings.Fields("capture search select build audit retire maintain migrate install-hook install-cron status guard allow doctor pack kit export list accept pin unpin restore resolve rescope merge edit separate ignore create yard check"),
		"feedback":    {"await", "learn", "ack"},
		"telemetry":   {"on", "off", "status", "export"},
	}
	packWords = strings.Fields("import export seal list remove install update enable disable show grade scores reach mute unmute")

	// blockingCommands record only a start: they run until a review ends.
	blockingCommands = []string{"review", "plan", "feedback await", "_serve", "live", "preview"}

	flagNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

	markHookProcess = telemetry.MarkHookProcess
)

type commandState struct {
	active   bool
	name     string
	start    time.Time
	blocking bool
}

var (
	commandRunMu sync.Mutex
	commandRun   commandState
)

// commandTelemetryName is the descriptor name plus an allowlisted subcommand.
func commandTelemetryName(command string, args []string) string {
	if len(args) == 0 {
		return command
	}
	if !slices.Contains(subcommandWords[command], args[0]) {
		return command
	}
	name := command + " " + args[0]
	if command == "preferences" && (args[0] == "pack" || args[0] == "kit") && len(args) > 1 && slices.Contains(packWords, args[1]) {
		name += " " + args[1]
	}
	return name
}

// flagNames returns the sorted, unique names of the flags in args. Values are
// never recorded: a token counts only when its name looks like a flag name.
func flagNames(args []string) []string {
	seen := map[string]bool{}
	for _, arg := range args {
		if arg == "--" {
			break
		}
		if !strings.HasPrefix(arg, "-") {
			continue
		}
		name, _, _ := strings.Cut(strings.TrimLeft(arg, "-"), "=")
		if flagNamePattern.MatchString(name) {
			seen[name] = true
		}
	}
	names := make([]string, 0, len(seen))
	for name := range seen {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// startCommandTelemetry records the start of one command invocation.
func startCommandTelemetry(name string, args []string) {
	if !telemetry.Enabled() {
		return
	}
	flags := flagNames(args)
	telemetry.Record("command", map[string]any{"phase": "start", "name": name, "flags": flags})
	commandRunMu.Lock()
	commandRun.active = true
	commandRun.name = name
	commandRun.start = time.Now()
	commandRun.blocking = slices.Contains(blockingCommands, name)
	commandRunMu.Unlock()
}

// endCommandTelemetry records the end of the command once, from the single
// exit point. Blocking commands record no end.
func endCommandTelemetry(code int) {
	commandRunMu.Lock()
	run := commandRun
	commandRun.active = false
	commandRunMu.Unlock()
	if !run.active || run.blocking {
		return
	}
	telemetry.Record("command", map[string]any{
		"phase": "end", "name": run.name, "duration_ms": telemetry.Since(run.start), "exit": code,
	})
}

// isHookInvocation reports the preference hook and statusline processes, which
// run on every prompt or render and get their own events.
func isHookInvocation(command string, args []string) bool {
	return command == "preferences" && len(args) > 0 && (args[0] == "hook" || args[0] == "statusline")
}
