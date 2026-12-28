package preferences

import (
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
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
	for position, run := range readShellCommands(command) {
		dir, rest, ok := gitSubcommand(run.words, run.dir)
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

// Only the user may grant an override, switch off enforcement, have a script
// run unattended or let their prompts go to a model.
func runsPreferenceOverride(command string) bool {
	for _, run := range readShellCommands(command) {
		for i := 0; i+1 < len(run.words); i++ {
			if run.words[i] != "preferences" {
				continue
			}
			switch run.words[i+1] {
			case "allow", "retire", "merge", "resolve", "edit", "rescope", "unpin":
				return true
			case "learning":
				if slices.Contains(run.words[i+2:], "on") || slices.Contains(run.words[i+2:], "off") {
					return true
				}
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

var gitValueOptions = []string{"-C", "-c", "--git-dir", "--work-tree", "--namespace", "--config-env"}

func gitSubcommand(words []string, dir string) (segmentDir string, rest []string, ok bool) {
	if len(words) < 2 || path.Base(words[0]) != "git" {
		return "", nil, false
	}
	segmentDir = dir
	i := 1
	for i < len(words) && strings.HasPrefix(words[i], "-") {
		if slices.Contains(gitValueOptions, words[i]) && i+1 < len(words) {
			if words[i] == "-C" && !strings.Contains(words[i+1], unresolvedText) {
				segmentDir = resolveDir(segmentDir, words[i+1])
			}
			i++
		}
		i++
	}
	if i >= len(words) {
		return "", nil, false
	}
	return segmentDir, words[i:], true
}

// The short options of git commit that take a value, in the same word or the
// next one, and the long ones that may take it from the next word.
const commitShortValues = "mFCct"

var commitLongValues = []string{"--message", "--file", "--author", "--date", "--fixup", "--squash", "--template", "--cleanup", "--trailer", "--reuse-message", "--reedit-message"}

//nolint:gocyclo // One case per form an option takes on the command line.
func parseCommitArgs(action *gitAction, run shellCommand) {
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
	args := expandAlternatives(action.Args)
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
		case slices.Contains(commitLongValues, name):
			if !attached {
				text = next()
			}
			value(name, text)
		case strings.HasPrefix(arg, "--"):
			action.All = action.All || arg == "--all"
			include = include || arg == "--include"
		default:
			flags, rest := arg[1:], ""
			if at := strings.IndexAny(flags, commitShortValues+"Su"); at >= 0 {
				option := flags[at : at+1]
				flags, rest = flags[:at], flags[at+1:]
				if strings.Contains(commitShortValues, option) {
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
	if !include && !slices.ContainsFunc(paths, func(name string) bool { return strings.Contains(name, unresolvedText) }) {
		action.Paths = paths
	}
	// Format checks are skipped for a message only the shell can tell.
	if message := strings.Join(messages, "\n\n"); message != "" && !strings.Contains(message, unresolvedText) {
		action.Message = message
	}
}

func (a *gitAction) readMessageFile(name string, run shellCommand) {
	text := run.input
	if name != "-" {
		text = run.files[resolveDir(a.Dir, name)]
		a.MessageFile = name
	}
	if !strings.Contains(text, unresolvedText) {
		a.Message = strings.TrimSpace(text)
	}
}

func (a gitAction) messageIn(dir string) string {
	if a.Message != "" || a.MessageFile == "" || strings.Contains(a.MessageFile, unresolvedText) {
		return a.Message
	}
	text, _ := os.ReadFile(resolveDir(dir, a.MessageFile))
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
