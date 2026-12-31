package secretguard

import (
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/BSH2409/hunkyard/internal/shellscript"
)

// namedFile is a file as a command names it.
type namedFile struct {
	folder, name string
	// isNamedOnly is judged without looking on disk: it is in a commit, or in a
	// folder the search has yet to find.
	isNamedOnly bool
}

func (u userPatterns) secretOf(f namedFile) string {
	if f.isNamedOnly {
		return u.secretNamed(path.Join(filepath.ToSlash(f.folder), f.name))
	}
	return u.secretIn(shellscript.Resolve(f.folder, f.name))
}

// program is one that prints the files it is given.
type program struct {
	valued []string
	// takesExpression is a program whose first operand is no file, unless one
	// of the options in expression gives it.
	takesExpression bool
	expression      []string
}

var (
	plain  = program{}
	search = program{
		valued:          []string{"-A", "-B", "-C", "-m", "-e", "-f", "-g", "-t", "-T", "--regexp", "--file", "--glob", "--include", "--exclude", "--exclude-dir", "--type", "--max-count", "--context"},
		takesExpression: true,
		expression:      []string{"-e", "-f", "--regexp", "--file"},
	}
	awk = program{valued: []string{"-F", "-v", "-f"}, takesExpression: true, expression: []string{"-f", "--file"}}
	jq  = program{valued: []string{"-f", "--from-file"}, takesExpression: true, expression: []string{"-f", "--from-file"}}
)

// Programs that only use a file, such as ssh -i or docker --env-file, are not
// here: they do not show it to the agent.
var printers = map[string]program{
	"cat": plain, "bat": plain, "batcat": plain, "less": plain, "more": plain, "tac": plain, "nl": plain, "rev": plain,
	"xxd": plain, "hexdump": plain, "od": plain, "strings": plain, "base64": plain, "base32": plain,
	"sort": plain, "uniq": plain, "paste": plain, "fold": plain, "fmt": plain, "column": plain,
	"diff": plain, "sdiff": plain, "comm": plain, "join": plain,
	"tr": {takesExpression: true}, "read": plain, "mapfile": plain, "readarray": plain, "nc": plain,
	"head": {valued: []string{"-n", "-c"}},
	"tail": {valued: []string{"-n", "-c"}},
	"cut":  {valued: []string{"-d", "-f", "-c", "-b"}},
	"grep": search, "egrep": search, "fgrep": search, "zgrep": search, "rg": search, "ag": search, "ack": search,
	"sed": {valued: []string{"-e", "-f", "--expression", "--file"}, takesExpression: true, expression: []string{"-e", "-f", "--expression", "--file"}},
	"awk": awk, "gawk": awk, "mawk": awk,
	"jq": jq, "yq": jq,
}

func (u userPatterns) filesPrinted(cwd string, commands []shellscript.Command) []namedFile {
	var files []namedFile
	for _, run := range commands {
		folder := shellscript.Resolve(cwd, run.Dir)
		words := shellscript.ExpandAlternatives(run.Words)
		var names []string
		name := path.Base(words[0])
		if gitFolder, rest, isGit := shellscript.GitSubcommand(words, folder); isGit {
			files = append(files, filesPrintedByGit(gitFolder, rest)...)
			continue
		}
		switch printer, isPrinter := printers[name]; {
		case isPrinter:
			arguments := shellscript.ReadArguments(words[1:], printer.valued...)
			if printsNoLine(name, arguments) {
				continue
			}
			names = append(printer.files(arguments), run.InputFile)
			if name == "rg" || strings.HasSuffix(name, "grep") {
				files = append(files, u.searchedGlobs(folder, words)...)
			}
		case name == "cp" || name == "mv" || name == "ln":
			names = u.disguisedSources(folder, words[1:])
		case name == "curl":
			names = filesUploaded(words[1:])
		case name == "find":
			files = append(files, u.filesPrintedByFind(folder, words)...)
		}
		files = append(files, expanded(folder, names)...)
	}
	return files
}

func (p program) files(arguments shellscript.Arguments) []string {
	names := slices.Concat(arguments.Operands, arguments.Paths)
	isGiven := slices.ContainsFunc(p.expression, func(option string) bool {
		if strings.HasPrefix(option, "--") {
			return slices.ContainsFunc(arguments.Flags, func(flag string) bool { return flag == option || strings.HasPrefix(flag, option+"=") })
		}
		return arguments.Has(option[1:])
	})
	if p.takesExpression && !isGiven && len(names) > 0 {
		return names[1:]
	}
	return names
}

func printsNoLine(name string, arguments shellscript.Arguments) bool {
	switch {
	case name == "sed":
		return arguments.Has("i", "--in-place")
	case name == "rg" || strings.HasSuffix(name, "grep"):
		return arguments.Has("qcl", "--quiet", "--silent", "--count", "--files-with-matches")
	}
	return false
}

// searchedGlobs has the files that rg -g and grep --include limit a search to.
func (u userPatterns) searchedGlobs(folder string, words []string) []namedFile {
	var files []namedFile
	for i, word := range words {
		option, glob, hasValue := strings.Cut(word, "=")
		if option != "-g" && option != "--glob" && option != "--include" {
			continue
		}
		if !hasValue && i+1 < len(words) {
			glob = words[i+1]
		}
		files = append(files, u.globbedFiles(folder, glob)...)
	}
	return files
}

// filesPrintedByFind has what find hands to a program that prints it.
func (u userPatterns) filesPrintedByFind(folder string, words []string) []namedFile {
	at := slices.IndexFunc(words, func(word string) bool { return word == "-exec" || word == "-execdir" })
	if at < 0 || at+1 == len(words) {
		return nil
	}
	name := path.Base(words[at+1])
	printer, isPrinter := printers[name]
	if !isPrinter || printsNoLine(name, shellscript.ReadArguments(words[at+2:], printer.valued...)) {
		return nil
	}
	var files []namedFile
	for i, word := range words[:at] {
		if slices.Contains([]string{"-name", "-iname", "-path"}, word) {
			files = append(files, u.globbedFiles(folder, words[i+1])...)
		}
	}
	return files
}

// disguisedSources has the sources whose copy would no longer look like a secret.
func (u userPatterns) disguisedSources(folder string, words []string) []string {
	names := shellscript.ReadArguments(words).Operands
	if len(names) < 2 {
		return nil
	}
	target := names[len(names)-1]
	info, err := os.Stat(shellscript.Resolve(folder, target))
	if strings.HasSuffix(target, "/") || err == nil && info.IsDir() || u.secretNamed(target) != "" {
		return nil
	}
	return names[:len(names)-1]
}

var uploadedFile = regexp.MustCompile(`^(?:-[dF]|--[\w-]+=)?(?:[\w.-]+=)?[@<]([^;]+)`)

func filesUploaded(words []string) []string {
	var names []string
	for i, word := range words {
		if upload := uploadedFile.FindStringSubmatch(word); upload != nil {
			names = append(names, upload[1])
		}
		if (word == "-T" || word == "--upload-file") && i+1 < len(words) {
			names = append(names, words[i+1])
		}
	}
	return names
}

func filesPrintedByGit(folder string, words []string) []namedFile {
	arguments := shellscript.ReadArguments(words[1:])
	names := slices.Concat(arguments.Operands, arguments.Paths)
	switch words[0] {
	case "show", "diff":
		if arguments.Has("s", "--stat", "--shortstat", "--numstat", "--name-only", "--name-status", "--quiet", "--no-patch") {
			return nil
		}
	case "log":
		if !arguments.Has("pu", "--patch") {
			return nil
		}
	case "grep":
		if printsNoLine("grep", arguments) {
			return nil
		}
		names = search.files(shellscript.ReadArguments(words[1:], search.valued...))
	case "cat-file", "blame", "annotate":
	default:
		return nil
	}
	files := expanded(folder, names)
	for _, name := range names {
		if _, inCommit, isInCommit := strings.Cut(name, ":"); isInCommit {
			files = append(files, namedFile{name: inCommit, isNamedOnly: true})
		}
	}
	return files
}

// expanded does what the shell does with * and ?, which skip hidden files unless
// the pattern starts with a dot.
func expanded(folder string, names []string) []namedFile {
	var files []namedFile
	for _, name := range names {
		switch {
		case name == "" || strings.Contains(name, shellscript.Unresolved):
		case strings.ContainsAny(name, "*?["):
			matches, _ := filepath.Glob(shellscript.Resolve(folder, name))
			for _, match := range matches {
				if base := filepath.Base(match); base[0] != '.' || filepath.Base(name)[0] == '.' {
					files = append(files, namedFile{folder: folder, name: path.Join(path.Dir(name), base)})
				}
			}
		default:
			files = append(files, namedFile{folder: folder, name: name})
		}
	}
	return files
}

// globbedFiles takes the glob of a search, which also matches in subfolders:
// one that spells out a secret file counts without looking for it.
func (u userPatterns) globbedFiles(folder, glob string) []namedFile {
	if strings.HasPrefix(glob, "!") {
		return nil
	}
	var files []namedFile
	for _, name := range strings.FieldsFunc(glob, func(c rune) bool { return strings.ContainsRune("{},", c) }) {
		name = path.Base(name)
		if spelled := strings.Trim(name, "*?"); u.secretNamed(spelled) != "" {
			files = append(files, namedFile{folder: folder, name: spelled, isNamedOnly: true})
		}
		files = append(files, expanded(folder, []string{name})...)
	}
	return files
}
