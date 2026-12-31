package preferences

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
)

const (
	packTierCore   = "core"
	packTierEdit   = "edit"
	packTierPrompt = "prompt"

	packCoreRuleLimit = 3
	packFileRuleGuide = 12
	packPathLimit     = 16
)

type packFile struct {
	Name      string              `json:"name"`
	Surface   string              `json:"surface"`
	Tier      string              `json:"tier,omitempty"`
	Languages []string            `json:"languages,omitempty"`
	Paths     []string            `json:"paths,omitempty"`
	Rules     []string            `json:"rules,omitempty"`
	Signals   map[string][]string `json:"signals,omitempty"`
}

var (
	packHeader       = regexp.MustCompile(`(?s)\A---\n(.*?)\n---\n`)
	packLanguageName = regexp.MustCompile(`^[a-z][a-z0-9+#-]{0,23}$`)
)

func parsePackFile(name, text string) (packFile, string, error) {
	file := packFile{Name: name, Surface: strings.TrimSuffix(path.Base(name), ".md")}
	header := packHeader.FindStringSubmatch(text)
	if header == nil {
		return file, text, nil
	}
	file.Surface, file.Tier = "", packTierPrompt
	for _, line := range strings.Split(header[1], "\n") {
		key, value, ok := strings.Cut(line, ":")
		value = strings.TrimSpace(value)
		if !ok {
			return file, "", fmt.Errorf("%s: header line %q is not key: value", name, line)
		}
		switch strings.TrimSpace(key) {
		case "surface":
			file.Surface = value
		case "tier":
			file.Tier = value
		case "languages":
			if value != "all" {
				file.Languages = commaList(value)
			}
		case "paths":
			file.Paths = commaList(value)
		default:
			return file, "", fmt.Errorf("%s: unknown header key %q", name, key)
		}
	}
	if err := file.validate(); err != nil {
		return file, "", err
	}
	return file, text[len(header[0]):], nil
}

// topic is the name pack show takes for the file.
func (f packFile) topic() string { return strings.TrimSuffix(path.Base(f.Name), ".md") }

func (f packFile) validate() error {
	if !slices.Contains(surfaces, f.Surface) {
		return fmt.Errorf("%s: header needs a known surface", f.Name)
	}
	if !slices.Contains([]string{packTierCore, packTierEdit, packTierPrompt}, f.Tier) {
		return fmt.Errorf("%s: tier must be core, edit or prompt", f.Name)
	}
	for _, language := range f.Languages {
		if !packLanguageName.MatchString(language) {
			return fmt.Errorf("%s: invalid language %q", f.Name, language)
		}
	}
	if len(f.Paths) > packPathLimit {
		return fmt.Errorf("%s: at most %d paths", f.Name, packPathLimit)
	}
	for _, glob := range f.Paths {
		if len(glob) > 120 || strings.Contains(glob, "..") || strings.HasPrefix(glob, "/") {
			return fmt.Errorf("%s: invalid path glob %q", f.Name, glob)
		}
	}
	return nil
}

func commaList(value string) []string {
	items := []string{}
	for _, item := range strings.Split(value, ",") {
		if item = strings.TrimSpace(item); item != "" {
			items = append(items, item)
		}
	}
	return sortedUnique(items)
}

var languageExtensions = map[string]string{
	".rb": "ruby", ".rake": "ruby", ".gemspec": "ruby", "Gemfile": "ruby", "Rakefile": "ruby",
	".go": "go",
	".py": "python",
	".ts": "typescript", ".tsx": "typescript", ".mts": "typescript", ".cts": "typescript",
	".js": "javascript", ".jsx": "javascript", ".mjs": "javascript", ".cjs": "javascript",
	".php": "php", ".rs": "rust", ".java": "java", ".kt": "kotlin", ".swift": "swift",
	".c": "c", ".h": "c", ".cc": "cpp", ".cpp": "cpp", ".hpp": "cpp", ".cs": "csharp",
	".sql": "sql", ".sh": "shell", ".bash": "shell", ".css": "css", ".scss": "css", ".html": "html",
}

func languageOf(name string) string {
	base := path.Base(strings.ReplaceAll(name, "\\", "/"))
	if language, ok := languageExtensions[base]; ok {
		return language
	}
	return languageExtensions[path.Ext(base)]
}

func (f packFile) appliesToEdit(name string, match func(pattern, name string) bool) bool {
	if len(f.Languages) > 0 && !slices.Contains(f.Languages, languageOf(name)) {
		return false
	}
	if len(f.Paths) == 0 {
		return true
	}
	return slices.ContainsFunc(f.Paths, func(glob string) bool { return match(glob, name) })
}
