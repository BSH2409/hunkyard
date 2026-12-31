package reviewrequests

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/BSH2409/hunkyard/internal/atomicfile"
)

const (
	cronBegin = "# BEGIN HUNKYARD REVIEW REQUESTS"
	cronEnd   = "# END HUNKYARD REVIEW REQUESTS"
	// Cron starts nothing more often than each minute, so every job polls twice.
	cronSchedule = "* * * * *"
	PollInterval = 30 * time.Second
)

// InstallCron adds the poller to the user's crontab, or updates it there.
func InstallCron(home, executable string) error {
	line := fmt.Sprintf("%s PATH=%s %s _review-requests >> %s 2>&1", cronSchedule, quoted(cronSearchPath()), quoted(executable), quoted(LogFile(home)))
	// Cron reads a bare percent sign as a line break.
	line = strings.ReplaceAll(line, "%", `\%`)
	if strings.ContainsAny(line, "\r\n") {
		return errors.New("a folder with a line break in its name cannot be in a cron job")
	}
	if err := os.MkdirAll(folderIn(home), 0o700); err != nil {
		return err
	}
	return changeCrontab(home, cronBegin+"\n"+line+"\n"+cronEnd+"\n")
}

func RemoveCron(home string) error { return changeCrontab(home, "") }

func HasCron() bool {
	table, err := readCrontab()
	return err == nil && strings.Contains(table, cronBegin+"\n")
}

func quoted(text string) string { return "'" + strings.ReplaceAll(text, "'", `'\''`) + "'" }

// cronSearchPath has the folders of the programs that a review starts, which cron does
// not search by itself.
func cronSearchPath() string {
	var folders []string
	for _, program := range []string{"gh", "codex", "claude", "node", "git"} {
		found, err := exec.LookPath(program)
		if folder := filepath.Dir(found); err == nil && filepath.IsAbs(folder) && !strings.Contains(folder, ":") && !slices.Contains(folders, folder) {
			folders = append(folders, folder)
		}
	}
	for _, folder := range []string{"/usr/local/bin", "/usr/bin", "/bin"} {
		if !slices.Contains(folders, folder) {
			folders = append(folders, folder)
		}
	}
	return strings.Join(folders, ":")
}

// changeCrontab replaces Hunkyard's own block and nothing else. An empty block
// removes it.
func changeCrontab(home, block string) error {
	table, err := readCrontab()
	if err != nil {
		return err
	}
	changed := table
	before, rest, hasBlock := strings.Cut(table, cronBegin+"\n")
	_, after, isWhole := strings.Cut(rest, cronEnd+"\n")
	// A second beginning, inside or after the block, can have somebody's jobs in it.
	switch {
	case hasBlock && (!isWhole || strings.Contains(rest, cronBegin)):
		return errors.New("the block of Hunkyard's review requests in your crontab is damaged. Remove it with crontab -e")
	case hasBlock:
		changed = before + block + after
	case block != "":
		if table != "" && !strings.HasSuffix(table, "\n") {
			table += "\n"
		}
		changed = table + block
	}
	if changed == table {
		return nil
	}
	if err := os.MkdirAll(folderIn(home), 0o700); err != nil {
		return err
	}
	if err := atomicfile.Replace(filepath.Join(folderIn(home), "crontab.bak"), []byte(table), 0o600); err != nil {
		return err
	}
	if _, err := runCrontab(changed, "-"); err != nil {
		return err
	}
	if written, err := readCrontab(); err != nil || written != changed {
		_, restoreErr := runCrontab(table, "-")
		return errors.Join(errors.New("the crontab did not take the change"), err, restoreErr)
	}
	return nil
}

func readCrontab() (string, error) {
	table, err := runCrontab("", "-l")
	if err != nil && strings.Contains(strings.ToLower(err.Error()), "no crontab for") {
		return "", nil
	}
	return table, err
}

func runCrontab(input string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, "crontab", args...)
	command.Stdin = strings.NewReader(input)
	var stderr bytes.Buffer
	command.Stderr = &stderr
	output, err := command.Output()
	if err != nil {
		return "", fmt.Errorf("crontab: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return string(output), nil
}
