package main

import (
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/BSH2409/hunkyard/internal/clicmd"
)

const completionUsage = "Usage: hunkyard completion <bash|zsh|fish>\n\nPrint shell code that registers Hunkyard Tab completion."

var completionScripts = map[string]string{
	"bash": `_hunkyard_complete() {
    local candidate
    COMPREPLY=()
    while IFS= read -r candidate; do
        COMPREPLY+=("$candidate")
    done < <(command "$1" _complete "${COMP_WORDS[@]:1:COMP_CWORD-1}" "$2")
}
complete -o bashdefault -o default -F _hunkyard_complete hunkyard
`,
	"zsh": `_hunkyard_complete() {
    local -a candidates
    candidates=("${(@f)$(command "$words[1]" _complete "${(@)words[2,CURRENT-1]}" "$PREFIX")}")
    compadd -a candidates || _files
}
compdef _hunkyard_complete hunkyard
`,
	"fish": `function __hunkyard_complete
    set -l words (commandline -opc)
    set -l prefix (commandline -ct)
    command $words[1] _complete $words[2..-1] "$prefix"
end
complete -c hunkyard -a '(__hunkyard_complete)'
`,
}

var completionSubcommands = map[string]string{
	"completion":       "bash fish zsh",
	"feedback":         "await learn ack",
	"preferences":      "accept allow audit build capture check create doctor edit export guard ignore install-cron install-hook kit list maintain merge migrate pack pin rescope resolve restore retire search select separate status statusline unpin yard",
	"preferences kit":  "install list remove",
	"preferences pack": "disable enable export grade import install list mute reach remove scores seal show unmute update",
	"telemetry":        "on off status summary export",
}

const reviewCompletionFlags = "--base-branch --help --host --no-open --output --port --quiet --range --session --skills-file"

var completionFlags = map[string]string{
	"":                         reviewCompletionFlags + " --version",
	"review":                   reviewCompletionFlags,
	"install":                  "--force --global --help",
	"yard":                     "--no-mouse --root",
	"preferences yard":         "--no-mouse --root",
	"preferences list":         "--json --root",
	"preferences pack":         "--cwd --json --root --scope",
	"preferences pack show":    "--topic",
	"preferences pack install": "--yes",
	"preferences pack update":  "--yes",
	"preferences kit":          "--json --root",
	"preferences kit install":  "--kit --with --yes",
	"status":                   "--json",
	"update":                   "--check --json --to --yes",
}

func runCompletion(args []string) {
	if len(args) != 1 || completionScripts[args[0]] == "" {
		fmt.Fprintln(os.Stderr, completionUsage)
		clicmd.ExitCode(2)
		return
	}
	fmt.Print(completionScripts[args[0]])
}

func completionCandidates(args []string) []string {
	if len(args) == 0 {
		return nil
	}
	words, prefix := args[:len(args)-1], args[len(args)-1]
	if slices.Contains(words, "--") {
		return nil
	}
	path := strings.Join(words, " ")
	var candidates []string
	switch {
	case strings.HasPrefix(prefix, "-"):
		for _, depth := range []int{1, 2, 3} {
			if depth <= len(words) {
				candidates = append(candidates, strings.Fields(completionFlags[strings.Join(words[:depth], " ")])...)
			}
		}
		if len(words) == 0 || strings.HasPrefix(words[0], "-") {
			candidates = strings.Fields(completionFlags[""])
		}
	case path == "" || path == "help":
		candidates = append(visibleCommandNames(), "help")
	case len(words) > 0 && words[0] == "install" && !slices.ContainsFunc(words[1:], func(word string) bool {
		return !strings.HasPrefix(word, "-")
	}):
		candidates = append(availableIntegrations(), "all", "claude", claudeStatuslineTarget, "prompts")
	default:
		candidates = strings.Fields(completionSubcommands[path])
	}
	matches := slices.DeleteFunc(candidates, func(candidate string) bool {
		return !strings.HasPrefix(candidate, prefix)
	})
	slices.Sort(matches)
	return slices.Compact(matches)
}
