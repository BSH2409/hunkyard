package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/BSH2409/hunkyard/internal/clicmd"
	"github.com/BSH2409/hunkyard/internal/detached"
	"github.com/BSH2409/hunkyard/internal/reviewrequests"
	"github.com/BSH2409/hunkyard/internal/tools"
)

const toolsReviewsUsage = `Usage: hunkyard tools reviews [--json | --clear]

List the pull requests that the review-requests tool knows, with the space its
files use. --json also prints the findings and the text it posted. --clear
deletes everything about past reviews; requests count from then on.`

// runReviewRequestsPoll is the cron job of one minute.
func runReviewRequestsPoll([]string) {
	home, err := os.UserHomeDir()
	if err != nil {
		failReviewRequests(err)
	}
	secondPollAt := time.Now().Add(reviewrequests.PollInterval)
	err = pollReviewRequests(home)
	time.Sleep(time.Until(secondPollAt))
	if err = errors.Join(err, pollReviewRequests(home)); err != nil {
		failReviewRequests(err)
	}
}

// pollReviewRequests starts a worker that outlives it, so that a review never holds
// up the next poll.
func pollReviewRequests(home string) error {
	hasWork, err := reviewrequests.Poll(context.Background(), home, time.Now())
	if hasWork {
		err = errors.Join(err, startReviewWorker(home))
	}
	return err
}

func startReviewWorker(home string) error {
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	log, err := os.OpenFile(reviewrequests.LogFile(home), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer log.Close()
	command := exec.Command(executable, "_review-requests-worker")
	command.Stdout, command.Stderr = log, log
	return detached.Start(command)
}

func runReviewRequestsWorker([]string) {
	home, err := os.UserHomeDir()
	if err == nil {
		err = reviewrequests.Work(context.Background(), home)
	}
	if err != nil {
		failReviewRequests(err)
	}
}

func failReviewRequests(err error) {
	fmt.Fprintf(os.Stderr, "%s %v\n", time.Now().Format(time.RFC3339), err)
	clicmd.ExitCode(1)
}

func switchReviewRequests(home string, on bool) error {
	path := tools.File(home)
	if !on {
		if err := reviewrequests.RemoveCron(home); err != nil {
			return err
		}
		if err := tools.Switch(path, tools.Claude, tools.ReviewRequests, false); err != nil {
			return err
		}
		return reviewrequests.Stop(home)
	}
	switches, err := tools.Read(path)
	if err != nil {
		return err
	}
	executable, err := reviewRequestsReady(switches)
	if err != nil {
		return err
	}
	// Switching on what is on already must not skip the requests of today.
	if !switches.IsOn(tools.Claude, tools.ReviewRequests) {
		if err := reviewrequests.CountFrom(home, switches.List(tools.ReviewAccounts), time.Now()); err != nil {
			return err
		}
	}
	if err := reviewrequests.InstallCron(home, executable); err != nil {
		return err
	}
	return tools.Switch(path, tools.Claude, tools.ReviewRequests, true)
}

// reviewRequestsReady names the first thing that is missing and how to get it.
func reviewRequestsReady(switches tools.Switches) (executable string, err error) {
	switch {
	case switches.Webhook == "":
		return "", errors.New("set the chat that gets the messages first: hunkyard tools notify URL")
	case len(switches.List(tools.ReviewAccounts)) == 0:
		return "", errors.New("set your GitHub logins first: hunkyard tools set review-requests.accounts 'octocat, octocat-work'")
	case len(switches.List(tools.ReviewRepositories)) == 0:
		return "", errors.New("set the repositories first: hunkyard tools set review-requests.repositories 'my-company/*'")
	}
	host := switches.Option(tools.ReviewAgent)
	for _, needed := range []struct{ program, help string }{
		{"gh", "install the GitHub CLI from https://cli.github.com"},
		{host, "install " + host + ", or choose the other agent: hunkyard tools set review-requests.agent codex|claude"},
		{"crontab", "install cron: it runs the check every 30 seconds"},
	} {
		if _, err := exec.LookPath(needed.program); err != nil {
			return "", fmt.Errorf("%s is not on PATH: %s", needed.program, needed.help)
		}
	}
	for _, login := range switches.List(tools.ReviewAccounts) {
		if err := reviewrequests.CheckLogin(context.Background(), login); err != nil {
			return "", fmt.Errorf("gh is not signed in as %s. Run: gh auth login", login)
		}
	}
	return os.Executable()
}

func runToolsReviews(args []string) {
	home, err := os.UserHomeDir()
	if err == nil {
		err = toolsReviews(os.Stdout, home, args)
	}
	switch {
	case errors.Is(err, errToolsSetUsage):
		fmt.Fprintln(os.Stderr, toolsReviewsUsage)
		clicmd.ExitCode(2)
	case err != nil:
		fmt.Fprintln(os.Stderr, err)
		clicmd.ExitCode(1)
	}
}

func toolsReviews(stdout io.Writer, home string, args []string) error {
	if len(args) > 1 || len(args) == 1 && !slices.Contains([]string{"--json", "--clear"}, args[0]) {
		return errToolsSetUsage
	}
	if slices.Contains(args, "--clear") {
		if err := reviewrequests.Clear(home, time.Now()); err != nil {
			return err
		}
		fmt.Fprintln(stdout, "Deleted the private copies, the records and the logs.")
		return nil
	}
	records, size, err := reviewrequests.Reviews(home)
	if err != nil {
		return err
	}
	if slices.Contains(args, "--json") {
		if records == nil {
			records = []reviewrequests.Record{}
		}
		encoder := json.NewEncoder(stdout)
		encoder.SetIndent("", "  ")
		return encoder.Encode(map[string]any{"reviews": records, "bytes": size})
	}
	if len(records) == 0 {
		fmt.Fprintln(stdout, "No review requests yet.")
	}
	width := 0
	for _, record := range records {
		width = max(width, len(fmt.Sprintf("%s#%d", record.Repository, record.Number)))
	}
	for _, record := range records {
		title := strings.Map(func(r rune) rune {
			if unicode.IsControl(r) {
				return ' '
			}
			return r
		}, record.Title)
		fmt.Fprintf(stdout, "%-8s %s  %-*s  %s\n", record.State, record.LastActivity.Local().Format("2006-01-02 15:04"), width, fmt.Sprintf("%s#%d", record.Repository, record.Number), title)
	}
	fmt.Fprintf(stdout, "\n%.1f MB used in ~/.hunkyard/review-requests\n", float64(size)/(1<<20))
	return nil
}
