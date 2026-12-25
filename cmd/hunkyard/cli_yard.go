package main

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/BSH2409/hunkyard/internal/browser"
	"github.com/BSH2409/hunkyard/internal/clicmd"
	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/session"
	"github.com/BSH2409/hunkyard/internal/yardtui"
)

const yardUsage = `Usage: hunkyard yard [--no-mouse] [--root DIR]

Open Hunkyard in the terminal: what is waiting for you, the suggestions to
decide, your rules and the installed packs. Needs an interactive terminal on
Linux or macOS. To review a file named yard, use hunkyard ./yard.`

func runYard(command yardtui.Command, args []string) {
	clicmd.ExitCode(yardtui.Run(command, args, machineReviews{}, os.Stdin, os.Stdout, os.Stderr))
}

// machineReviews is the reviews on this machine, as the terminal Yard lists
// and opens them.
type machineReviews struct{}

func (machineReviews) List(ctx context.Context) ([]yardtui.Review, error) {
	entries, err := session.ListInbox(ctx)
	if err != nil {
		return nil, err
	}
	reviews := make([]yardtui.Review, 0, len(entries))
	for _, entry := range entries {
		reviews = append(reviews, yardReview(entry))
	}
	return reviews, nil
}

func (machineReviews) Open(review yardtui.Review) (string, error) {
	url := review.URL
	if review.State == yardtui.ReviewPaused {
		// The browser is opened below, where the Yard can tell if it fails.
		resumed, err := session.ResumePausedReview(review.Key, "--no-open")
		if err != nil {
			return "", err
		}
		url = resumed
	}
	global, _, _ := config.LoadConfigFile(config.GlobalConfigPath())
	return url, openedWithin(browserStartTime, func() error { return browser.Open(url, global.OpenCmd) })
}

// browserStartTime is how long a browser command may take to fail. One
// still running after that is the browser itself, open.
const browserStartTime = 3 * time.Second

func openedWithin(limit time.Duration, open func() error) error {
	result := make(chan error, 1)
	go func() { result <- open() }()
	select {
	case err := <-result:
		return err
	case <-time.After(limit):
		return nil
	}
}

var yardReviewStates = map[string]yardtui.ReviewState{
	"waiting_for_reviewer": yardtui.ReviewWaiting,
	"agent_working":        yardtui.ReviewAgentWorking,
	"paused":               yardtui.ReviewPaused,
	"unreachable":          yardtui.ReviewUnreachable,
}

func yardReview(entry session.InboxEntry) yardtui.Review {
	lastActivity, _ := time.Parse(time.RFC3339, entry.LastActivity)
	return yardtui.Review{
		Key:          entry.Key,
		Title:        reviewTitle(entry.Label, entry.Cwd),
		Repository:   entry.Repository,
		Branch:       entry.Branch,
		Folder:       underHome(entry.Cwd),
		State:        yardReviewStates[entry.State],
		Round:        entry.Round,
		OpenComments: entry.Unresolved,
		URL:          entry.URL,
		LastActivity: lastActivity,
	}
}

var commitID = regexp.MustCompile(`\b([0-9a-f]{8})[0-9a-f]{32}\b`)

// reviewTitle is an inbox label short enough for a list row: a plan by its
// name, commits by their first characters, and paths from folder or home.
func reviewTitle(label, folder string) string {
	if strings.HasPrefix(underHome(label), "~/.hunkyard/plans/") && filepath.Base(label) == "current.md" {
		return "plan " + filepath.Base(filepath.Dir(label))
	}
	if folder != "" {
		label = strings.ReplaceAll(label, folder+"/", "")
	}
	return commitID.ReplaceAllString(strings.TrimPrefix(underHome(label), "range:"), "$1")
}

// underHome writes the home folder as ~ in the paths of text.
func underHome(text string) string {
	home, err := os.UserHomeDir()
	if err != nil {
		return text
	}
	if text == home {
		return "~"
	}
	return strings.ReplaceAll(text, home+"/", "~/")
}
