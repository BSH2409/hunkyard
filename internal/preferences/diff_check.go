package preferences

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// DiffCheck tests the lines a change adds in the files its globs name. A
// Pattern tests each line alone; a Script is given the whole files. The built-in
// checks have the same shape as the user's own, which a guard carries.
type DiffCheck struct {
	Name    string   `json:"name"`
	Files   []string `json:"files"`
	Message string   `json:"message"`
	Pattern string   `json:"pattern,omitempty"` // RE2, so no pattern can stall a hook
	// Script is the digest of the script stored for the check. A stored file
	// that no longer matches it does not run.
	Script string `json:"script,omitempty"`
}

// AddedLine is one line a change adds.
type AddedLine struct {
	Path   string
	Number int
	Text   string
}

// ChangedFile is a file with the lines a change adds to it.
type ChangedFile struct {
	Path    string
	Content string
	Added   []AddedLine
}

const (
	maxCheckFiles   = 12
	maxCheckPattern = 500
	maxCheckMessage = 120
)

var checkName = regexp.MustCompile(`^[a-z][a-z0-9_]{2,47}$`)

var javaScriptFiles = []string{"*.js", "*.mjs", "*.cjs", "*.jsx", "*.ts", "*.tsx"}

var builtInChecks = map[string]DiffCheck{
	"js_console_log": {
		Files: javaScriptFiles, Message: "console call left in code",
		Pattern: `\bconsole\.(?:log|debug|info|trace|dir)\s*\(`,
	},
	"todo_without_owner": {
		Files: []string{"*"}, Message: "TODO without an owner",
		Pattern: `\b(?:TODO|FIXME|XXX)\b(?:[^(]|$|\(\)|\([^)]*$)`,
	},
	"skipped_test_added": {
		Files: []string{"*_test.go", "*.spec.*", "*.test.*", "*_spec.rb", "test_*", "*_test.py"}, Message: "test skipped",
		Pattern: `\bt\.Skip(?:f|Now)?\s*\(|\b(?:it|test|describe)\.skip\s*\(|^\s*x(?:it|describe|test)\b|\bpytest\.mark\.skip|@unittest\.skip|\bskip\s*\(?\s*["']`,
	},
	"ruby_single_line_def": {
		Files: []string{"*.rb"}, Message: "single-line method definition",
		Pattern: `^\s*def\s+(?:\S.*;|\S.*\bend\s*$|[\w.?!]+(?:\([^)]*\))?\s*=\s*\S)`,
	},
	"ruby_semicolon_statement": {
		Files: []string{"*.rb"}, Message: "statements joined with ';'",
		// Skips quoted text and stops at a comment.
		Pattern: `^(?:[^"'#;]|"(?:[^"\\]|\\.)*"|'(?:[^'\\]|\\.)*')*;`,
	},
}

// validate refuses a check of the user's own that could not work or would
// flag almost every line.
func (c DiffCheck) validate() error {
	switch _, builtIn := builtInChecks[c.Name]; {
	case !checkName.MatchString(c.Name):
		return fmt.Errorf("a check name is 3 to 48 lowercase letters, digits and underscores, starting with a letter")
	case builtIn:
		return fmt.Errorf("%s is a built-in check; choose another name", c.Name)
	case len(c.Files) == 0 || len(c.Files) > maxCheckFiles || slices.ContainsFunc(c.Files, func(glob string) bool { return strings.TrimSpace(glob) == "" }):
		return fmt.Errorf("a check needs 1 to %d file globs, such as *.rb", maxCheckFiles)
	case normalize(c.Message) == "" || utf8.RuneCountInString(c.Message) > maxCheckMessage || strings.ContainsAny(c.Message, "\r\n"):
		return fmt.Errorf("a check needs a one-line message of at most %d characters", maxCheckMessage)
	case (c.Pattern == "") == (c.Script == ""):
		return fmt.Errorf("a check needs either a pattern or a script")
	case c.Script != "":
		return nil
	case len(c.Pattern) > maxCheckPattern:
		return fmt.Errorf("a check pattern is at most %d characters", maxCheckPattern)
	}
	pattern, err := regexp.Compile(c.Pattern)
	if err != nil {
		return err
	}
	if pattern.MatchString("") {
		return fmt.Errorf("the pattern matches an empty line, so it would flag almost every line")
	}
	return nil
}

func (c DiffCheck) sameAs(other DiffCheck) bool {
	return c.Name == other.Name && c.Message == other.Message && c.Pattern == other.Pattern && c.Script == other.Script && slices.Equal(c.Files, other.Files)
}

// lineFinding is one added line a check flags.
type lineFinding struct {
	line    AddedLine
	message string
}

// runCheck reports the added lines of files that c flags, file by file.
func (s *Store) runCheck(c DiffCheck, files []ChangedFile) ([]lineFinding, error) {
	inFiles := c.fileMatcher()
	files = slices.DeleteFunc(slices.Clone(files), func(f ChangedFile) bool { return len(f.Added) == 0 || !inFiles(f.Path) })
	if len(files) == 0 {
		return nil, nil
	}
	if c.Script != "" {
		return s.runScript(c, files)
	}
	pattern, err := regexp.Compile(c.Pattern)
	if err != nil {
		return nil, err
	}
	var findings []lineFinding
	for _, file := range files {
		for _, line := range file.Added {
			if pattern.MatchString(line.Text) {
				findings = append(findings, lineFinding{line: line, message: c.Message})
			}
		}
	}
	return findings, nil
}

func (c DiffCheck) fileMatcher() func(path string) bool {
	matchers := make([]func(string) bool, len(c.Files))
	for i, glob := range c.Files {
		matchers[i] = guardPatternMatcher(glob)
	}
	return func(path string) bool {
		return slices.ContainsFunc(matchers, func(matches func(string) bool) bool { return matches(path) })
	}
}

// exampleFile is "path:content" as a new file with those lines.
func exampleFile(example string) ChangedFile {
	path, content, _ := strings.Cut(example, ":")
	return newFile(path, content)
}

func newFile(path, content string) ChangedFile {
	file := ChangedFile{Path: path, Content: content}
	for i, text := range strings.Split(strings.TrimSuffix(content, "\n"), "\n") {
		file.Added = append(file.Added, AddedLine{Path: path, Number: i + 1, Text: text})
	}
	return file
}
