package session

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var commitID = regexp.MustCompile(`\b([0-9a-f]{8})[0-9a-f]{32}\b`)

func ReviewTitle(label, folder string) string {
	if strings.HasPrefix(UnderHome(label), "~/.hunkyard/plans/") && filepath.Base(label) == "current.md" {
		return "plan " + filepath.Base(filepath.Dir(label))
	}
	if folder != "" {
		label = strings.ReplaceAll(label, folder+"/", "")
	}
	return commitID.ReplaceAllString(strings.TrimPrefix(UnderHome(label), "range:"), "$1")
}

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
