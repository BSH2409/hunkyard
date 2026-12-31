package preferences

import (
	"os"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/BSH2409/hunkyard/internal/denials"
	"github.com/BSH2409/hunkyard/internal/shellscript"
)

type gitAction struct {
	Verb        string
	Dir         string
	Message     string
	MessageFile string
	All         bool
	Args        []string
	Paths       []string
	Position    int
}

func gitActions(command string) []gitAction {
	var actions []gitAction
	for position, run := range shellscript.Read(command) {
		dir, rest, ok := shellscript.GitSubcommand(run.Words, run.Dir)
		if !ok || rest[0] != "commit" && rest[0] != "push" {
			continue
		}
		action := gitAction{Verb: rest[0], Dir: dir, Args: rest[1:], Position: position}
		if action.Verb == "commit" {
			parseCommitArgs(&action, run)
		}
		actions = append(actions, action)
	}
	return actions
}

// Only the user may grant an override, switch off enforcement, have a script or
// a test command run unattended or let their prompts go to a model.
func runsUserOnlyCommand(command string) bool {
	commands := shellscript.Read(command)
	if denials.IsUserOnly(commands) {
		return true
	}
	for _, run := range commands {
		for i := 0; i+1 < len(run.Words); i++ {
			if run.Words[i] != "preferences" {
				continue
			}
			switch run.Words[i+1] {
			case "allow", "retire", "merge", "resolve", "edit", "rescope", "unpin":
				return true
			case "guard":
				flags := run.Words[i+2:]
				savesScript := slices.Contains(flags, "add") && slices.ContainsFunc(flags, func(word string) bool {
					name, _, _ := strings.Cut(strings.TrimLeft(word, "-"), "=")
					return strings.HasPrefix(word, "-") && name == "script"
				})
				if slices.Contains(flags, "remove") || savesScript {
					return true
				}
			case "learning":
				if slices.Contains(run.Words[i+2:], "on") || slices.Contains(run.Words[i+2:], "off") {
					return true
				}
			}
		}
	}
	return false
}

// The short options of git commit that take a value, in the same word or the
// next one, and the long ones that may take it from the next word.
const commitShortValueOptions = "mFCct"

var commitLongValueOptions = []string{"--message", "--file", "--author", "--date", "--fixup", "--squash", "--template", "--cleanup", "--trailer", "--reuse-message", "--reedit-message"}

//nolint:gocyclo // One case per form an option takes on the command line.
func parseCommitArgs(action *gitAction, run shellscript.Command) {
	var messages, paths []string
	include := false
	value := func(option, text string) {
		switch option {
		case "m", "--message":
			messages = append(messages, text)
		case "F", "--file":
			action.readMessageFile(text, run)
		}
	}
	args := shellscript.ExpandAlternatives(action.Args)
	for i := 0; i < len(args); i++ {
		arg := args[i]
		next := func() string {
			i++
			if i < len(args) {
				return args[i]
			}
			return ""
		}
		name, text, attached := strings.Cut(arg, "=")
		switch {
		case arg == "--":
			paths, i = append(paths, args[i+1:]...), len(args)
		case !strings.HasPrefix(arg, "-") || arg == "-":
			paths = append(paths, arg)
		case slices.Contains(commitLongValueOptions, name):
			if !attached {
				text = next()
			}
			value(name, text)
		case strings.HasPrefix(arg, "--"):
			action.All = action.All || arg == "--all"
			include = include || arg == "--include"
		default:
			flags, rest := arg[1:], ""
			if at := strings.IndexAny(flags, commitShortValueOptions+"Su"); at >= 0 {
				option := flags[at : at+1]
				flags, rest = flags[:at], flags[at+1:]
				if strings.Contains(commitShortValueOptions, option) {
					if rest == "" {
						rest = next()
					}
					value(option, rest)
				}
			}
			action.All = action.All || strings.Contains(flags, "a")
			include = include || strings.Contains(flags, "i")
		}
	}
	if !include && !slices.ContainsFunc(paths, func(name string) bool { return strings.Contains(name, shellscript.Unresolved) }) {
		action.Paths = paths
	}
	// Format checks are skipped for a message only the shell can tell.
	if message := strings.Join(messages, "\n\n"); message != "" && !strings.Contains(message, shellscript.Unresolved) {
		action.Message = message
	}
}

func (a *gitAction) readMessageFile(name string, run shellscript.Command) {
	text := run.Input
	if name != "-" {
		text = run.Files[shellscript.Resolve(a.Dir, name)]
		a.MessageFile = name
	}
	if !strings.Contains(text, shellscript.Unresolved) {
		a.Message = strings.TrimSpace(text)
	}
}

func (a gitAction) messageIn(dir string) string {
	if a.Message != "" || a.MessageFile == "" || strings.Contains(a.MessageFile, shellscript.Unresolved) {
		return a.Message
	}
	text, _ := os.ReadFile(shellscript.Resolve(dir, a.MessageFile))
	return strings.TrimSpace(string(text))
}

func matchGuardPattern(pattern, name string) bool { return guardPatternMatcher(pattern)(name) }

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
