package preferences

import (
	"path"
	"regexp"
	"slices"
	"strings"
)

// gitAction is a git commit or push found in a shell command.
type gitAction struct {
	Verb    string
	Dir     string
	Message string
	All     bool
	Args    []string
	// Paths are the paths after `--`, when the commit takes only those.
	Paths []string
	// Position is the action's index in readShellCommands.
	Position int
}

// gitActions lists the git commits and pushes in a shell command, following
// a preceding `cd DIR` and `git -C DIR`.
func gitActions(command string) []gitAction {
	var actions []gitAction
	for position, run := range readShellCommands(command) {
		dir, rest, ok := gitSubcommand(run.words, run.dir)
		if !ok || rest[0] != "commit" && rest[0] != "push" {
			continue
		}
		action := gitAction{Verb: rest[0], Dir: dir, Args: rest[1:], Position: position}
		if action.Verb == "commit" {
			parseCommitArgs(&action)
		}
		actions = append(actions, action)
	}
	return actions
}

// runsPreferenceOverride reports whether a shell command would grant an
// override, switch off enforcement or have a script run unattended:
// `preferences allow`, `guard remove`, `guard add --script`, `retire`, or a
// curation command that can stop a rule applying (`merge`, `resolve`,
// `edit`, `rescope`, `unpin`). Only the user may do those.
func runsPreferenceOverride(command string) bool {
	for _, run := range readShellCommands(command) {
		for i := 0; i+1 < len(run.words); i++ {
			if run.words[i] != "preferences" {
				continue
			}
			switch run.words[i+1] {
			case "allow", "retire", "merge", "resolve", "edit", "rescope", "unpin":
				return true
			case "guard":
				flags := run.words[i+2:]
				savesScript := slices.Contains(flags, "add") && slices.ContainsFunc(flags, func(word string) bool {
					name, _, _ := strings.Cut(strings.TrimLeft(word, "-"), "=")
					return strings.HasPrefix(word, "-") && name == "script"
				})
				if slices.Contains(flags, "remove") || savesScript {
					return true
				}
			}
		}
	}
	return false
}

func parseCommitArgs(action *gitAction) {
	var messages []string
	args, paths := splitCommitPaths(action.Args)
	action.Paths = paths
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "-m" || arg == "--message":
			if i+1 < len(args) {
				messages = append(messages, args[i+1])
				i++
			}
		case strings.HasPrefix(arg, "--message="):
			messages = append(messages, strings.TrimPrefix(arg, "--message="))
		case arg == "--all":
			action.All = true
		case strings.HasPrefix(arg, "-") && !strings.HasPrefix(arg, "--"):
			flags := arg[1:]
			if strings.Contains(flags, "a") {
				action.All = true
			}
			if strings.HasSuffix(flags, "m") && i+1 < len(args) {
				messages = append(messages, args[i+1])
				i++
			} else if j := strings.Index(flags, "m"); j >= 0 && j < len(flags)-1 {
				messages = append(messages, flags[j+1:])
			}
		}
	}
	// Format checks are skipped for a message only the shell can tell.
	if message := strings.Join(messages, "\n\n"); !strings.Contains(message, unresolvedText) {
		action.Message = message
	}
}

// splitCommitPaths separates a commit's flags from the paths after `--` that
// it is limited to. There are none when it also takes the index, or when only
// the shell can tell a path.
func splitCommitPaths(args []string) (flags, paths []string) {
	end := slices.Index(args, "--")
	if end < 0 {
		return args, nil
	}
	flags, paths = args[:end], args[end+1:]
	if slices.Contains(flags, "-i") || slices.Contains(flags, "--include") ||
		slices.ContainsFunc(paths, func(name string) bool { return strings.Contains(name, unresolvedText) }) {
		return flags, nil
	}
	return flags, paths
}

func matchGuardPattern(pattern, name string) bool { return guardPatternMatcher(pattern)(name) }

// guardPatternMatcher matches repository-relative paths against a
// gitignore-style glob; a pattern without a slash matches the file name.
func guardPatternMatcher(pattern string) func(name string) bool {
	var expr strings.Builder
	expr.WriteString("^")
	for i := 0; i < len(pattern); i++ {
		switch {
		case strings.HasPrefix(pattern[i:], "**/"):
			expr.WriteString("(?:.*/)?")
			i += 2
		case strings.HasPrefix(pattern[i:], "**"):
			expr.WriteString(".*")
			i++
		case pattern[i] == '*':
			expr.WriteString("[^/]*")
		case pattern[i] == '?':
			expr.WriteString("[^/]")
		default:
			expr.WriteString(regexp.QuoteMeta(pattern[i : i+1]))
		}
	}
	expr.WriteString("$")
	compiled, err := regexp.Compile(expr.String())
	return func(name string) bool {
		if !strings.Contains(pattern, "/") {
			name = path.Base(name)
		}
		return err == nil && compiled.MatchString(name)
	}
}
