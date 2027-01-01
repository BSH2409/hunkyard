package reviewrequests

import (
	"bytes"
	"cmp"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

const (
	leftoverNames  = 150
	leftoverPlaces = 6
	// A name that stands in more places than this is a common word, such as execute.
	commonNamePlaces  = 40
	searchedFileLimit = 1_000_000
	leftoverLineCut   = 200
)

var (
	// Keywords of common languages, and of frameworks that define a name by a call.
	definition = regexp.MustCompile(`(?:^|[\s(])(?:def(?:\s+self\.)?|func(?:\s+\([^)]*\))?|fun|fn|function\*?|class|module|interface|protocol|struct|enum|trait|record|type|const|let|var|val|scope|attribute|page_action|member_action|collection_action|has_many|has_one|belongs_to|attr_accessor|attr_reader|attr_writer|define_method|alias_method|namespace|task)[\s.(]+[:"']?([A-Za-z_]\w{3,})`)
	// A method that has modifiers and a return type but no keyword, as in Java and C#.
	method               = regexp.MustCompile(`^\s*(?:(?:public|private|protected|internal|static|final|abstract|override|virtual|async)\s+)+(?:[\w<>\[\],.?]+\s+)?([A-Za-z_]\w{3,})\s*\(`)
	constant             = regexp.MustCompile(`^\s*([A-Z][A-Z0-9_]{3,})\s*=`)
	word                 = regexp.MustCompile(`[A-Za-z_]\w{3,}`)
	unsearchedExtensions = []string{".md", ".txt", ".rst", ".lock", ".svg", ".map"}
	unsearchedFolders    = []string{".git", "node_modules", "vendor"}
)

// leftover is a name whose definition the pull request removes, while other code
// still has it.
type leftover struct {
	name, from string
	places     []string
}

// removedNames are the names that the diff stops defining, with the file each was in.
func removedNames(sections map[string]string, files []string) map[string]string {
	removed, added := map[string]string{}, map[string]bool{}
	for _, file := range files {
		if slices.Contains(unsearchedExtensions, path.Ext(file)) {
			continue
		}
		section := sections[file]
		if strings.Contains(section, "\ndeleted file mode ") {
			stem, _, _ := strings.Cut(path.Base(file), ".")
			if stem = strings.TrimPrefix(stem, "_"); word.FindString(stem) == stem {
				removed[stem] = file
			}
		}
		isInHunk := false
		for line := range strings.Lines(section) {
			isInHunk = isInHunk || strings.HasPrefix(line, "@@ ")
			if !isInHunk || len(line) > lineLimit || line[0] != '-' && line[0] != '+' {
				continue
			}
			for _, pattern := range []*regexp.Regexp{definition, method, constant} {
				for _, match := range pattern.FindAllStringSubmatch(line[1:], -1) {
					if line[0] == '+' {
						added[match[1]] = true
					} else {
						removed[match[1]] = file
					}
				}
			}
		}
	}
	for name := range added {
		delete(removed, name)
	}
	return removed
}

// nameSearch counts where removed names still stand and keeps the first places of each.
type nameSearch struct {
	removed map[string]string
	found   map[string]int
	places  map[string][]string
}

func (s nameSearch) searchFile(shown string, text []byte) {
	number := 0
	for line := range bytes.Lines(text) {
		number++
		seen := map[string]bool{}
		for _, match := range word.FindAll(line, -1) {
			name := s.nameIn(string(match))
			if name == "" || seen[name] {
				continue
			}
			seen[name] = true
			if s.found[name]++; len(s.places[name]) < leftoverPlaces {
				s.places[name] = append(s.places[name], fmt.Sprintf("%s:%d: %s", shown, number, shortened(strings.TrimSpace(string(line)), leftoverLineCut)))
			}
		}
	}
}

// nameIn also finds an action in the route helper that Rails makes from it, such as
// enable_logs in admin_enable_logs_path.
func (s nameSearch) nameIn(text string) string {
	if s.removed[text] != "" {
		return text
	}
	route, isPath := strings.CutSuffix(text, "_path")
	if !isPath {
		if route, isPath = strings.CutSuffix(text, "_url"); !isPath {
			return ""
		}
	}
	for rest, hasMore := route, true; hasMore; _, rest, hasMore = strings.Cut(rest, "_") {
		if s.removed[rest] != "" {
			return rest
		}
	}
	return ""
}

func isSearched(info fs.FileInfo) bool {
	return info.Mode().IsRegular() && info.Size() <= searchedFileLimit && !slices.Contains(unsearchedExtensions, path.Ext(info.Name())) && !strings.HasSuffix(info.Name(), ".min.js")
}

// leftovers searches the whole private copy for the names that the pull request removes.
func (c checkout) leftovers(sections map[string]string) ([]leftover, error) {
	search := nameSearch{removedNames(sections, c.files), map[string]int{}, map[string][]string{}}
	if len(search.removed) == 0 {
		return nil, nil
	}
	err := filepath.WalkDir(c.folder, func(file string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if slices.Contains(unsearchedFolders, entry.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		info, err := entry.Info()
		if err != nil || !isSearched(info) {
			return err
		}
		text, err := os.ReadFile(file)
		if err != nil || bytes.IndexByte(text, 0) >= 0 {
			return err
		}
		search.searchFile(filepath.ToSlash(strings.TrimPrefix(file, c.folder+string(filepath.Separator))), text)
		return nil
	})
	if err != nil {
		return nil, err
	}
	var left []leftover
	for name, count := range search.found {
		if count <= commonNamePlaces {
			left = append(left, leftover{name, search.removed[name], search.places[name]})
		}
	}
	// The rarest names are the likeliest to mean what was removed.
	slices.SortFunc(left, func(a, b leftover) int {
		return cmp.Or(cmp.Compare(search.found[a.name], search.found[b.name]), strings.Compare(a.name, b.name))
	})
	return left[:min(len(left), leftoverNames)], nil
}

func leftoverList(left []leftover) string {
	var text strings.Builder
	text.WriteString("# What is removed and still named\n\n")
	for _, one := range left {
		fmt.Fprintf(&text, "- `%s`, removed from %s, still in:\n", one.name, one.from)
		for _, place := range one.places {
			fmt.Fprintf(&text, "  - %s\n", place)
		}
	}
	return text.String()
}
