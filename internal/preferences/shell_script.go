package preferences

import (
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

type shellCommand struct {
	words  []string
	dir    string
	input  string
	output string
	files  map[string]string // the script's, by the end of it
}

const unresolvedText = "\x00"

// One word that stands for several, from braces or a loop variable. It counts
// as unresolved wherever expandAlternatives is not called.
const (
	alternativesStart = unresolvedText + "{"
	alternativesNext  = unresolvedText + ","
	alternativesEnd   = unresolvedText + "}"
	alternativesLimit = 64
)

// Bounds the nested scripts read for one command, so a script that runs itself
// ends.
const shellScriptLimit = 32

var (
	shellInterpreters = map[string]bool{"sh": true, "bash": true, "zsh": true, "dash": true}
	shellKeywords     = []string{"{", "}", "!", "if", "then", "elif", "else", "fi", "while", "until", "do", "done", "time"}
	shellDeclarations = []string{"export", "local", "declare", "readonly"}
	shellAssignment   = regexp.MustCompile(`^([A-Za-z_]\w*)=`)
	shellParameter    = regexp.MustCompile(`^\$(?:([A-Za-z_]\w*)|\{([A-Za-z_]\w*)\}|\{[^}]*\}|[0-9?@*#!$-])`)
	shellRedirection  = regexp.MustCompile(`^(?:\d*|&)(<<<|<<-?|<>|<&|<|>>|>&|>\||>)`)
	shellHome         = regexp.MustCompile(`^~(?:[/\s;&|)]|$)`)
	shellBraces       = regexp.MustCompile(`^\{[^{}\s'"$` + "`" + `;&|()<>\\]*,[^{}\s'"$` + "`" + `;&|()<>\\]*\}`)
	hereDocumentName  = regexp.MustCompile(`^[ \t]*(?:'([^'\n]+)'|"([^"\n]+)"|(\\?)([\w.-]+))`)
)

// Commands that run the command after them, with their options that take a
// value and the operands before that command.
var commandPrefixes = map[string]struct {
	valued   []string
	operands int
}{
	"command": {},
	"env":     {valued: []string{"-u", "--unset", "-C", "--chdir"}},
	"exec":    {valued: []string{"-a"}},
	"ionice":  {valued: []string{"-c", "-n"}},
	"nice":    {valued: []string{"-n", "--adjustment"}},
	"nohup":   {},
	"setsid":  {},
	"stdbuf":  {valued: []string{"-i", "-o", "-e"}},
	"sudo":    {valued: []string{"-u", "-g", "-h", "-p", "-C", "-D"}},
	"time":    {valued: []string{"-f", "-o"}},
	"timeout": {valued: []string{"-k", "--kill-after", "-s", "--signal"}, operands: 1},
}

type shellReader struct {
	source    string
	at        int
	dir       string
	variables map[string]string
	script    *shellScript
	printed   []string
}

type shellScript struct {
	commands []shellCommand
	files    map[string]string
	nested   int
}

type pendingCommand struct {
	words   []string
	input   string
	output  string
	appends bool
}

func readShellCommands(command string) []shellCommand {
	return readShellScript(command).commands
}

func readShellScript(command string) *shellScript {
	home, _ := os.UserHomeDir()
	script := &shellScript{files: map[string]string{}}
	reader := shellReader{source: command, variables: map[string]string{"HOME": home}, script: script}
	reader.readList(0)
	return script
}

//nolint:gocyclo // One case per shell operator keeps the grammar in one place.
func (r *shellReader) readList(closing byte) {
	var command pendingCommand
	openCases := 0
	end := func() {
		r.run(command)
		command = pendingCommand{}
	}
	defer func() { end() }()
	for r.at < len(r.source) {
		c, rest := r.source[r.at], r.source[r.at:]
		switch {
		case c == ')' && openCases > 0:
			command = pendingCommand{}
			r.at++
		case c == closing:
			r.at++
			return
		case c == ' ' || c == '\t' || c == '\r':
			r.at++
		case strings.HasPrefix(rest, "\\\n"):
			r.at += 2
		case c == '#':
			line, _, _ := strings.Cut(rest, "\n")
			r.at += len(line)
		case strings.HasPrefix(rest, "<(") || strings.HasPrefix(rest, ">("):
			r.at += 2
			r.readSubshell()
		case shellRedirection.MatchString(rest):
			r.readRedirection(&command)
		case c == '|' && !strings.HasPrefix(rest, "||"):
			printed, _ := command.prints()
			end()
			command.input = printed
			r.at++
		case c == '(':
			end()
			if length := arithmeticLength(rest); length > 0 {
				r.at += length
				continue
			}
			r.at++
			r.readSubshell()
		case strings.IndexByte("\n;&|)", c) >= 0:
			end()
			r.at++
		default:
			word := r.readWord()
			if len(command.words) == 0 {
				switch word {
				case "case":
					openCases++
				case "esac":
					openCases--
				}
				if slices.Contains(shellKeywords, word) {
					continue
				}
			}
			command.words = append(command.words, word)
		}
	}
}

func (r *shellReader) readSubshell() shellReader {
	inner := r.nested(r.source)
	inner.at = r.at
	inner.readList(')')
	r.source, r.at = inner.source, inner.at
	return inner
}

func (r *shellReader) nested(source string) shellReader {
	return shellReader{source: source, dir: r.dir, variables: maps.Clone(r.variables), script: r.script}
}

func (r *shellReader) readRedirection(command *pendingCommand) {
	match := shellRedirection.FindStringSubmatch(r.source[r.at:])
	r.at += len(match[0])
	operator := match[1]
	if operator == "<<" || operator == "<<-" {
		command.input = r.cutHereDocument(operator == "<<-")
		return
	}
	for r.at < len(r.source) && strings.IndexByte(" \t", r.source[r.at]) >= 0 {
		r.at++
	}
	target := r.readWord()
	switch operator {
	case "<<<":
		command.input = target
	case ">", ">>", ">|":
		command.output, command.appends = target, operator == ">>"
	}
}

// The document is cut out of the source, so the rest of the operator's line is
// read as the shell reads it.
func (r *shellReader) cutHereDocument(indented bool) string {
	rest := r.source[r.at:]
	name := hereDocumentName.FindStringSubmatch(rest)
	line := strings.IndexByte(rest, '\n')
	if name == nil || line < len(name[0]) {
		return ""
	}
	terminator := name[1] + name[2] + name[4]
	document := rest[line+1:]
	for start := 0; start <= len(document); {
		text, _, more := strings.Cut(document[start:], "\n")
		candidate := text
		if indented {
			candidate = strings.TrimLeft(text, "\t")
		}
		// A substitution may close on the terminator's own line.
		after, found := strings.CutPrefix(candidate, terminator)
		if found && (after == "" || after[0] == ')') {
			r.source, r.at = rest[len(name[0]):line+1]+strings.TrimPrefix(document[start+len(text)-len(after):], "\n"), 0
			return r.expandDocument(document[:start], name[4] != "" && name[3] == "")
		}
		if !more {
			break
		}
		start += len(text) + 1
	}
	r.at += len(name[0])
	return ""
}

func (r *shellReader) expandDocument(document string, expands bool) string {
	if !expands {
		return document
	}
	inner := r.nested(document)
	return inner.readExpanded(0)
}

func (r *shellReader) readWord() string {
	var word strings.Builder
	for start := r.at; r.at < len(r.source); {
		c, rest := r.source[r.at], r.source[r.at:]
		switch {
		case strings.IndexByte(" \t\n;&|()<>", c) >= 0:
			return word.String()
		case strings.HasPrefix(rest, "\\\n"):
			r.at += 2
		case c == '\\' && len(rest) > 1:
			word.WriteByte(rest[1])
			r.at += 2
		case c == '\'' || c == '"' || strings.HasPrefix(rest, "$'") || strings.HasPrefix(rest, `$"`):
			word.WriteString(r.readQuoted())
		case c == '$' || c == '`':
			word.WriteString(r.readExpansion())
		case r.at == start && shellHome.MatchString(rest):
			word.WriteString(r.variables["HOME"])
			r.at++
		case shellBraces.MatchString(rest):
			braces := shellBraces.FindString(rest)
			word.WriteString(alternatives(strings.Split(braces[1:len(braces)-1], ",")))
			r.at += len(braces)
		default:
			word.WriteByte(c)
			r.at++
		}
	}
	return word.String()
}

func (r *shellReader) readQuoted() string {
	escaped := r.source[r.at] == '$'
	if escaped {
		r.at++
	}
	quote := r.source[r.at]
	r.at++
	switch {
	case quote == '"':
		return r.readExpanded('"')
	case escaped:
		return r.readEscaped()
	}
	text, _, _ := strings.Cut(r.source[r.at:], "'")
	r.at = min(r.at+len(text)+1, len(r.source))
	return text
}

func (r *shellReader) readExpanded(closing byte) string {
	var text strings.Builder
	for r.at < len(r.source) {
		c, rest := r.source[r.at], r.source[r.at:]
		switch {
		case closing != 0 && c == closing:
			r.at++
			return text.String()
		case strings.HasPrefix(rest, "\\\n"):
			r.at += 2
		case c == '\\' && len(rest) > 1 && (rest[1] == closing || strings.IndexByte("\\$`", rest[1]) >= 0):
			text.WriteByte(rest[1])
			r.at += 2
		case c == '$' || c == '`':
			text.WriteString(r.readExpansion())
		default:
			text.WriteByte(c)
			r.at++
		}
	}
	return text.String()
}

func (r *shellReader) readEscaped() string {
	var text strings.Builder
	for ; r.at < len(r.source); r.at++ {
		c := r.source[r.at]
		if c == '\'' {
			r.at++
			break
		}
		if c == '\\' && r.at+1 < len(r.source) {
			r.at++
			c = r.source[r.at]
			switch c {
			case 'n':
				c = '\n'
			case 't':
				c = '\t'
			}
		}
		text.WriteByte(c)
	}
	return text.String()
}

func (r *shellReader) readExpansion() string {
	rest := r.source[r.at:]
	length := arithmeticLength(strings.TrimPrefix(rest, "$"))
	switch parameter := shellParameter.FindStringSubmatch(rest); {
	case rest[0] == '`':
		quoted, _, _ := strings.Cut(strings.ReplaceAll(rest[1:], "\\`", "\\\x01"), "`")
		inner := r.nested(strings.ReplaceAll(quoted, "\\\x01", "`"))
		inner.readList(0)
		r.at = min(r.at+len(quoted)+2, len(r.source))
		return unresolvedText + rest[:min(len(quoted)+2, len(rest))]
	case length > 0:
		r.at += length + 1
		return unresolvedText + rest[:length+1]
	case strings.HasPrefix(rest, "$("):
		r.at += 2
		inner := r.readSubshell()
		if len(inner.printed) == 1 && inner.printed[0] != unresolvedText {
			return strings.TrimRight(inner.printed[0], "\n")
		}
		return unresolvedText + strings.TrimSuffix(rest, r.source[r.at:])
	case parameter != nil:
		r.at += len(parameter[0])
		if value, known := r.variables[parameter[1]+parameter[2]]; known {
			return value
		}
		return unresolvedText + parameter[0]
	}
	r.at++
	return "$"
}

func arithmeticLength(text string) int {
	if !strings.HasPrefix(text, "((") {
		return 0
	}
	depth := 0
	for i := range len(text) {
		switch text[i] {
		case '(':
			depth++
		case ')':
			depth--
		}
		if depth == 0 {
			if text[i-1] == ')' {
				return i + 1
			}
			return 0
		}
	}
	return 0
}

func (c pendingCommand) prints() (string, bool) {
	if len(c.words) == 0 || c.input == "" || c.output != "" {
		return "", false
	}
	return c.input, c.words[0] == "cat" || c.words[0] == "tee"
}

func (r *shellReader) run(command pendingCommand) {
	command.words = r.applyEnvironment(command.words)
	if len(command.words) == 0 {
		return
	}
	text, known := command.prints()
	if !known {
		text = unresolvedText
	}
	r.printed = append(r.printed, text)
	r.write(command)
	name, args := path.Base(command.words[0]), command.words[1:]
	switch {
	case slices.Contains(shellDeclarations, name):
		r.assign(args)
	case name == "for" && len(args) > 0:
		delete(r.variables, args[0])
		if values := expandAlternatives(args[1:]); len(values) > 1 && values[0] == "in" && !slices.ContainsFunc(values, func(value string) bool { return strings.Contains(value, unresolvedText) }) {
			r.variables[args[0]] = alternatives(values[1:])
		}
	case name == "cd":
		r.changeDir(args)
	case (name == "." || name == "source") && len(args) > 0:
		inner := r.runScript(r.script.files[resolveDir(r.dir, args[0])])
		r.dir, r.variables = inner.dir, inner.variables
	case shellInterpreters[name]:
		r.runScript(r.interpreted(command))
	default:
		r.script.commands = append(r.script.commands, shellCommand{command.words, r.dir, command.input, command.output, r.script.files})
		r.runScript(r.startedScript(command))
	}
}

func (r *shellReader) applyEnvironment(words []string) []string {
	for i := 0; i < len(words); {
		prefix, known := commandPrefixes[path.Base(words[i])]
		switch {
		case shellAssignment.MatchString(words[i]):
			i++
		case !known:
			return words[i:]
		default:
			i++
			for i < len(words) && strings.HasPrefix(words[i], "-") {
				if slices.Contains(prefix.valued, words[i]) {
					i++
				}
				i++
			}
			i += prefix.operands
		}
	}
	r.assign(words)
	return nil
}

func alternatives(words []string) string {
	return alternativesStart + strings.Join(words, alternativesNext) + alternativesEnd
}

func expandAlternatives(words []string) []string {
	var expanded []string
	for i, word := range words {
		before, rest, found := strings.Cut(word, alternativesStart)
		choices, after, closed := strings.Cut(rest, alternativesEnd)
		if !found || !closed || len(expanded) > alternativesLimit {
			expanded = append(expanded, word)
			continue
		}
		for choice := range strings.SplitSeq(choices, alternativesNext) {
			expanded = append(expanded, expandAlternatives([]string{before + choice + after})...)
		}
		if len(expanded) > alternativesLimit {
			return append(expanded[:alternativesLimit], words[i+1:]...)
		}
	}
	return expanded
}

func (r *shellReader) startedScript(command pendingCommand) string {
	if strings.Contains(command.words[0], "/") {
		return r.script.files[resolveDir(r.dir, command.words[0])]
	}
	if slices.ContainsFunc(command.words, func(word string) bool { return shellInterpreters[path.Base(word)] }) {
		return command.input
	}
	return ""
}

func (r *shellReader) assign(words []string) {
	for _, word := range words {
		if name, value, assigned := strings.Cut(word, "="); assigned {
			r.variables[name] = value
		}
	}
}

func (r *shellReader) changeDir(args []string) {
	target := r.variables["HOME"]
	for _, arg := range args {
		if arg == "-" || !strings.HasPrefix(arg, "-") {
			target = arg
			break
		}
	}
	if target != "-" && !strings.Contains(target, unresolvedText) {
		r.dir = resolveDir(r.dir, target)
	}
}

func (r *shellReader) write(command pendingCommand) {
	files := []string{command.output}
	switch command.words[0] {
	case "cat":
	case "tee":
		files = command.words[1:]
	default:
		return
	}
	for _, name := range files {
		if name == "" || command.input == "" || strings.HasPrefix(name, "-") {
			continue
		}
		name = resolveDir(r.dir, name)
		if command.appends {
			r.script.files[name] += command.input
		} else {
			r.script.files[name] = command.input
		}
	}
}

func (r *shellReader) interpreted(command pendingCommand) string {
	args := command.words[1:]
	for i, arg := range args {
		if strings.HasPrefix(arg, "-") && strings.HasSuffix(arg, "c") && i+1 < len(args) {
			return args[i+1]
		}
	}
	for _, arg := range args {
		if !strings.HasPrefix(arg, "-") {
			return r.script.files[resolveDir(r.dir, arg)]
		}
	}
	return command.input
}

func (r *shellReader) runScript(source string) shellReader {
	inner := r.nested(source)
	if source != "" && r.script.nested < shellScriptLimit {
		r.script.nested++
		inner.readList(0)
	}
	return inner
}

func resolveDir(dir, name string) string {
	if filepath.IsAbs(name) {
		return filepath.Clean(name)
	}
	return filepath.Join(dir, name)
}
