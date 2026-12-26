package main

import (
	"context"
	"os"
	"time"

	"github.com/BSH2409/hunkyard/internal/browser"
	"github.com/BSH2409/hunkyard/internal/clicmd"
	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/doctortui"
	"github.com/BSH2409/hunkyard/internal/session"
	"github.com/BSH2409/hunkyard/internal/termui"
	"github.com/BSH2409/hunkyard/internal/yardtui"
)

const yardUsage = `Usage: hunkyard yard [--no-mouse] [--root DIR]

Open Hunkyard in the terminal: what is waiting for you, the suggestions to
decide, your rules and the installed packs. Needs an interactive terminal on
Linux or macOS. To review a file named yard, use hunkyard ./yard.`

func runYard(command yardtui.Command, args []string) {
	clicmd.ExitCode(yardtui.Run(command, args, machineReviews{}, doctorOnScreen, os.Stdin, os.Stdout, os.Stderr))
}

func doctorOnScreen(screen *termui.Screen) (hasLeft bool, err error) {
	setup, err := newMachineSetup()
	if err != nil {
		return false, err
	}
	return doctortui.Show(screen, setup, termui.ColorEnabled(os.LookupEnv))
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
	// The review may have paused or ended since it was listed. The browser is
	// opened below, where the Yard can tell if it fails.
	url, err := session.ResumePausedReview(review.Key, "--no-open")
	if err != nil {
		return "", err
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
		Title:        session.ReviewTitle(entry.Label, entry.Cwd),
		Repository:   entry.Repository,
		Branch:       entry.Branch,
		Folder:       session.UnderHome(entry.Cwd),
		State:        yardReviewStates[entry.State],
		Round:        entry.Round,
		OpenComments: entry.Unresolved,
		URL:          entry.URL,
		LastActivity: lastActivity,
	}
}
