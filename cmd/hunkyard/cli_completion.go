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

// completionSubcommands names only the commands with an interactive terminal
// screen, and the words that lead to one. hunkyard help lists every command.
var completionSubcommands = map[string]string{
	"":            "doctor preferences resume tools yard",
	"preferences": "yard",
}

var completionFlags = map[string]string{
	"yard":             "--no-mouse --root",
	"doctor":           "--no-mouse --json",
	"tools":            "--no-mouse --json",
	"preferences yard": "--no-mouse --root",
	"resume":           "--list --no-open",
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
	candidates := strings.Fields(completionSubcommands[strings.Join(words, " ")])
	if strings.HasPrefix(prefix, "-") {
		candidates = nil
		for depth := range words {
			candidates = append(candidates, strings.Fields(completionFlags[strings.Join(words[:depth+1], " ")])...)
		}
	}
	matches := slices.DeleteFunc(candidates, func(candidate string) bool {
		return !strings.HasPrefix(candidate, prefix)
	})
	return matches
}
