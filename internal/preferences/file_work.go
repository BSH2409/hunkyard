package preferences

import (
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/BSH2409/hunkyard/internal/shellscript"
)

var (
	scriptRunners = regexp.MustCompile(`^(?:python[\d.]*|node|ruby)$`)
	scriptWrites  = regexp.MustCompile(`write_text\(|\.write\(|open\([^)\n]*,\s*['"][wa]|writeFileSync|File\.write`)
	// A name joined to a folder with + is left out: the folder is unknown.
	quotedFileName = regexp.MustCompile(`(?:^|[^+\s\w])\s*['"]([\w./~@-]*[\w-]\.\w{1,5})['"]`)
)

// fileWork is what a tool call does with files, by absolute path: the ones it
// names, and the text it writes to those it changes. For a script that text is
// the source from where it names the file, for an in-place editor the command.
type fileWork struct {
	named   []string
	written map[string]string
}

func toolFileWork(toolName string, input map[string]any, cwd string) fileWork {
	if !editTools[toolName] {
		if name := textField(input["file_path"]); name != "" {
			return fileWork{named: []string{shellscript.Resolve(cwd, name)}}
		}
		return shellFileWork(shellscript.CommandText(input["command"]), cwd)
	}
	work := fileWork{written: map[string]string{}}
	for _, name := range editedPaths(toolName, input) {
		work.written[shellscript.Resolve(cwd, name)] = editedText(input)
	}
	return work
}

func shellFileWork(command, cwd string) fileWork {
	commands := shellscript.Read(command)
	work := fileWork{written: map[string]string{}}
	for name, text := range scriptFiles(commands) {
		if !strings.Contains(name, shellscript.Unresolved) {
			work.written[shellscript.Resolve(cwd, name)] = text
		}
	}
	for _, c := range commands {
		dir := shellscript.Resolve(cwd, c.Dir)
		if source := inlineScript(c); scriptWrites.MatchString(source) {
			for _, at := range quotedFileName.FindAllStringSubmatchIndex(source, -1) {
				name := shellscript.Resolve(dir, source[at[2]:at[3]])
				if _, found := work.written[name]; !found {
					work.written[name] = source[at[2]-1:]
				}
			}
			continue
		}
		files := filesOfKnownType(c.Words[1:], dir)
		if !editsInPlace(c.Words) {
			work.named = append(work.named, files...)
			continue
		}
		for _, name := range files {
			work.written[name] = strings.Join(c.Words, " ")
		}
	}
	return work
}

// scriptFiles returns the text of the files the commands write, by name.
func scriptFiles(commands []shellscript.Command) map[string]string {
	if len(commands) == 0 {
		return nil
	}
	return commands[0].Files
}

// inlineScript is the source a script runner gets on its command line or its
// input, or "".
func inlineScript(c shellscript.Command) string {
	if !scriptRunners.MatchString(path.Base(c.Words[0])) {
		return ""
	}
	for i, word := range c.Words {
		if (word == "-c" || word == "-e") && i+1 < len(c.Words) {
			return c.Words[i+1]
		}
	}
	return c.Input
}

func editsInPlace(words []string) bool {
	flag := map[string]*regexp.Regexp{"sed": sedInPlace, "perl": perlInPlace}[path.Base(words[0])]
	return flag != nil && slices.ContainsFunc(words[1:], flag.MatchString)
}

var (
	sedInPlace  = regexp.MustCompile(`^(?:-[nErsuz]*i|--in-place)`)
	perlInPlace = regexp.MustCompile(`^-[pnl0\d]*i`)
)

// filesOfKnownType are the files with a known type that words name, directly or
// as a glob, where one match stands for all.
func filesOfKnownType(words []string, dir string) []string {
	var files []string
	for _, word := range words {
		if fileType(word) == "" {
			continue
		}
		name := shellscript.Resolve(dir, word)
		if strings.ContainsAny(word, "*?[") {
			matches, _ := filepath.Glob(name)
			files = append(files, matches[:min(len(matches), 1)]...)
		} else if info, err := os.Stat(name); err == nil && info.Mode().IsRegular() {
			files = append(files, name)
		}
	}
	return files
}

// documentTypes are the file types that have rules but no language.
var documentTypes = map[string]string{".md": "markdown", ".yml": "yaml", ".yaml": "yaml"}

func fileType(name string) string {
	if language := languageOf(name); language != "" {
		return language
	}
	return documentTypes[path.Ext(name)]
}

// repositoryFile is a file in a working tree and the tree's root.
type repositoryFile struct {
	name string
	root string
}

// firstOfEachType keeps, for every file type among names, the first file by
// name that is in a working tree.
func firstOfEachType(names []string) map[string]repositoryFile {
	first := map[string]repositoryFile{}
	for _, name := range sortedUnique(names) {
		kind := fileType(name)
		if _, found := first[kind]; found || kind == "" {
			continue
		}
		if root := workingTreeRoot(filepath.Dir(name)); root != "" {
			first[kind] = repositoryFile{name: name, root: root}
		}
	}
	return first
}

func (work fileWork) writtenNames() []string { return slices.Collect(maps.Keys(work.written)) }
