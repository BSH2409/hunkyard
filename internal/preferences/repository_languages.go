package preferences

import (
	"os"
	"path/filepath"
	"slices"
)

// A global rule with one of these surfaces applies only where that language
// is in play, so the always-routed naming surface cannot carry a Ruby rule
// into a Go prompt.
var languageSurfaces = []string{"rails", "ruby", "wordpress"}

var repositoryLanguageMarkers = []struct {
	surface string
	paths   []string
}{
	{"ruby", []string{"Gemfile"}},
	{"rails", []string{"config/application.rb"}},
	{"wordpress", []string{"wp-config.php", "wp-content"}},
}

func repositoryLanguages(cwd string) []string {
	if cwd == "" {
		return nil
	}
	root := cwd
	for dir := cwd; ; dir = filepath.Dir(dir) {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			root = dir
			break
		}
		if filepath.Dir(dir) == dir {
			break
		}
	}
	var languages []string
	for _, marker := range repositoryLanguageMarkers {
		if slices.ContainsFunc(marker.paths, func(name string) bool {
			_, err := os.Stat(filepath.Join(root, name))
			return err == nil
		}) {
			languages = append(languages, marker.surface)
		}
	}
	return languages
}

// Repository rules are already specific to one codebase, so only global
// rules are gated.
func matchesLanguage(r rule, languages []string) bool {
	if record(r["scope"])["kind"] == "repository" {
		return true
	}
	named := namedLanguages(stringValues(r["surfaces"]))
	return len(named) == 0 || slices.ContainsFunc(named, func(surface string) bool { return slices.Contains(languages, surface) })
}

func namedLanguages(surfaces []string) []string {
	return slices.DeleteFunc(slices.Clone(surfaces), func(surface string) bool { return !slices.Contains(languageSurfaces, surface) })
}
