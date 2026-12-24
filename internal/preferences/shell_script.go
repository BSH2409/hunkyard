package preferences

import (
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
)

// shellScript is a shell command made ready for simpleCommands. Comments
// are left out and here-documents moved to documents. What runs in
// parentheses, or in a substitution outside double quotes, becomes commands
// of its own, and a variable the command sets is replaced by its value.
type shellScript struct {
	text      string
	documents []string
}

var (
	hereDocumentStart = regexp.MustCompile(`^<<(-?)[ \t]*(?:'([\w.-]+)'|"([\w.-]+)"|\\?([\w.-]+))`)
	documentMark      = regexp.MustCompile(`\x00(\d+)\x00`)
	variableSet       = regexp.MustCompile(`^([A-Za-z_]\w*)=(?:"([^"]*)"|'([^']*)'|([^\s;&|()"'<>]*))(?:[\s;&]|$)`)
	variableUse       = regexp.MustCompile(`^\$(?:([A-Za-z_]\w*)|\{([A-Za-z_]\w*)\})`)
	shellKeywords     = []string{"{", "!", "if", "then", "elif", "else", "while", "until", "do", "time"}
)

const shellWordBreaks = " \t\n;&|("

//nolint:gocyclo // A single pass keeps quoting, nesting and here-document rules in one place.
func readShellScript(command string) shellScript {
	var script shellScript
	var text strings.Builder
	var nesting []byte
	home, _ := os.UserHomeDir()
	variables := map[string]string{"HOME": home}
	within := func(open byte) bool { return len(nesting) > 0 && nesting[len(nesting)-1] == open }
	write := func(part string) {
		if slices.Contains(nesting, '"') {
			part = strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(part)
		}
		text.WriteString(part)
	}
	separate := func(inQuotes string) {
		if slices.Contains(nesting, '"') {
			text.WriteString(inQuotes)
		} else {
			text.WriteString(";")
		}
	}
	for i := 0; i < len(command); i++ {
		c, rest := command[i], command[i:]
		wordStart := !within('"') && (i == 0 || strings.IndexByte(shellWordBreaks, command[i-1]) >= 0)
		if set := variableSet.FindStringSubmatch(rest); wordStart && set != nil {
			setShellVariable(variables, set[1], set[2]+set[4], set[3])
		}
		switch {
		case c == '\\' && len(rest) > 1:
			text.WriteString(rest[:2])
			i++
		case c == '"' && within('"'):
			nesting = nesting[:len(nesting)-1]
			write(`"`)
		case c == '"':
			write(`"`)
			nesting = append(nesting, '"')
		case c == '\'' && !within('"'):
			end := strings.IndexByte(rest[1:], '\'') + 2
			if end == 1 {
				end = len(rest)
			}
			write(rest[:end])
			i += end - 1
		case c == '#' && wordStart:
			end := strings.IndexByte(rest, '\n')
			if end < 0 {
				end = len(rest)
			}
			i += end - 1
		case strings.HasPrefix(rest, "<<<") && !within('"'):
			write("<<<")
			i += 2
		case strings.HasPrefix(rest, "<<") && !within('"'):
			start, body, after, found := cutHereDocument(rest)
			if !found {
				write("<<")
				i++
				continue
			}
			fmt.Fprintf(&text, " \x00%d\x00 ", len(script.documents))
			script.documents = append(script.documents, body)
			command, i = command[:i+start]+after, i+start-1
		case strings.HasPrefix(rest, "$("):
			separate("$(")
			nesting = append(nesting, '(')
			i++
		case c == '(' && !within('"'):
			separate("(")
			nesting = append(nesting, '(')
		case c == ')' && !within('"'):
			if within('(') {
				nesting = nesting[:len(nesting)-1]
			}
			separate(")")
		case c == '$':
			name := variableUse.FindStringSubmatch(rest)
			if name == nil {
				write("$")
				continue
			}
			value, known := variables[name[1]+name[2]]
			if !known {
				value = name[0]
			}
			write(value)
			i += len(name[0]) - 1
		case c == '~' && wordStart && (len(rest) == 1 || strings.IndexByte("/ \t\n;&|)", rest[1]) >= 0):
			write(home)
		default:
			text.WriteByte(c)
		}
	}
	script.text = text.String()
	return script
}

// setShellVariable forgets a variable set to something only the shell knows.
func setShellVariable(variables map[string]string, name, expandable, literal string) {
	known := !strings.Contains(expandable, "`") && !strings.Contains(expandable, "$(")
	value := literal + os.Expand(expandable, func(used string) string {
		if _, set := variables[used]; !set {
			known = false
		}
		return variables[used]
	})
	if known {
		variables[name] = value
	} else {
		delete(variables, name)
	}
}

// cutHereDocument splits a command starting at a here-document operator into
// the length of the operator, the document, and the command after the
// operator without the document.
func cutHereDocument(command string) (operator int, body, after string, found bool) {
	match := hereDocumentStart.FindStringSubmatch(command)
	if match == nil {
		return 0, "", "", false
	}
	operator = len(match[0])
	line := strings.IndexByte(command[operator:], '\n')
	if line < 0 {
		return 0, "", "", false
	}
	start := operator + line + 1
	indent := ""
	if match[1] == "-" {
		indent = `\t*`
	}
	end := regexp.MustCompile(`(?m)^` + indent + regexp.QuoteMeta(match[2]+match[3]+match[4]) + `$\n?`).FindStringIndex(command[start:])
	if end == nil {
		return 0, "", "", false
	}
	return operator, command[start : start+end[0]], command[operator:start] + command[start+end[1]:], true
}

// document returns the here-documents a word stands for, in place.
func (script shellScript) document(word string) (text string, found bool) {
	text = documentMark.ReplaceAllStringFunc(word, func(mark string) string {
		var index int
		if _, err := fmt.Sscanf(strings.Trim(mark, "\x00"), "%d", &index); err != nil || index >= len(script.documents) {
			return ""
		}
		found = true
		return script.documents[index]
	})
	return text, found
}

// input joins the here-documents a command reads.
func (script shellScript) input(words []string) (text string, found bool) {
	return script.document(strings.Join(documentMark.FindAllString(strings.Join(words, " "), -1), "\n"))
}

func (script shellScript) commands(fn func(words []string, dir string)) {
	simpleCommands(script.text, func(words []string, dir string) bool {
		for len(words) > 0 && slices.Contains(shellKeywords, words[0]) {
			words = words[1:]
		}
		if len(words) > 0 {
			fn(words, dir)
		}
		return false
	})
}
