package preferences

import (
	"os"
	"path/filepath"
	"slices"
)

// languageSurfaces are the surfaces that name a language or framework. A
// global rule carrying one applies only where that language is in play, so
// the always-routed naming surface cannot carry a Ruby rule into a Go prompt.
var languageSurfaces = []string{"rails", "ruby", "wordpress"}

// repositoryLanguageMarkers are the files at a repository's root that show
// it is written in a language surface.
var repositoryLanguageMarkers = []struct {
	surface string
	paths   []string
}{
	{"ruby", []string{"Gemfile"}},
	{"rails", []string{"config/application.rb"}},
	{"wordpress", []string{"wp-config.php", "wp-content"}},
}

// repositoryLanguages is the language surfaces of the repository holding
// cwd, read from marker files at its root: the nearest folder with a .git
// entry, or cwd itself outside a repository.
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

// matchesLanguage reports whether r may load where languages are in play:
// a repository rule always may, and a global rule only when it names none
// of the language surfaces or one of them is in play.
func matchesLanguage(r rule, languages []string) bool {
	if record(r["scope"])["kind"] == "repository" {
		return true
	}
	named := namedLanguages(stringValues(r["surfaces"]))
	return len(named) == 0 || slices.ContainsFunc(named, func(surface string) bool { return slices.Contains(languages, surface) })
}

// namedLanguages is the language surfaces among surfaces.
func namedLanguages(surfaces []string) []string {
	return slices.DeleteFunc(slices.Clone(surfaces), func(surface string) bool { return !slices.Contains(languageSurfaces, surface) })
}
