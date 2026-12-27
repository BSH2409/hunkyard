package session

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var commitID = regexp.MustCompile(`\b([0-9a-f]{8})[0-9a-f]{32}\b`)

// ReviewTitle is a review's label short enough for a list row: a plan by its
// name, commits by their first characters, and paths from folder or home.
func ReviewTitle(label, folder string) string {
	if strings.HasPrefix(UnderHome(label), "~/.hunkyard/plans/") && filepath.Base(label) == "current.md" {
		return "plan " + filepath.Base(filepath.Dir(label))
	}
	if folder != "" {
		label = strings.ReplaceAll(label, folder+"/", "")
	}
	return commitID.ReplaceAllString(strings.TrimPrefix(UnderHome(label), "range:"), "$1")
}

// UnderHome writes the home folder as ~ in the paths of text.
func UnderHome(text string) string {
	home, err := os.UserHomeDir()
	if err != nil {
		return text
	}
	if text == home {
		return "~"
	}
	return strings.ReplaceAll(text, home+"/", "~/")
}
