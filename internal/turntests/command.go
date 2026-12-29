package turntests

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/BSH2409/hunkyard/internal/localonly"
)

type outcome int

const (
	passed outcome = iota
	failed
	timedOut
	notStarted
	interrupted
)

// Exit codes a shell uses for a command it cannot run.
const (
	exitNotExecutable = 126
	exitNotFound      = 127
)

const outputLimit = 16 << 10

type testRun struct {
	outcome outcome
	// detail says how a run that did not pass ended.
	detail string
	spent  time.Duration
	output outputTail
}

// outputTail keeps the last outputLimit bytes written to it.
type outputTail struct{ kept []byte }

func (o *outputTail) Write(data []byte) (int, error) {
	o.kept = append(o.kept, data[max(0, len(data)-outputLimit):]...)
	if excess := len(o.kept) - outputLimit; excess > 0 {
		o.kept = append(o.kept[:0], o.kept[excess:]...)
	}
	return len(data), nil
}

func (r testRun) lastLines(count int) string {
	lines := strings.Split(strings.TrimSpace(strings.ToValidUTF8(string(r.output.kept), "")), "\n")
	return strings.Join(lines[max(0, len(lines)-count):], "\n")
}

func (r testRun) failureReport(command string) string {
	report := fmt.Sprintf("The user's test command failed after your edits (%s):\n\n%s", r.detail, command)
	if output := r.lastLines(sentLines); output != "" {
		report += "\n\nThe end of its output:\n\n" + output
	}
	return report
}

func runTests(root, command string, limit time.Duration) testRun {
	asked, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	limited, cancel := context.WithTimeout(asked, limit)
	defer cancel()

	var run testRun
	shell := shellCommand(limited, command)
	shell.Dir = root
	shell.Env = localonly.UserEnvironment()
	shell.Stdout, shell.Stderr = &run.output, &run.output
	shell.Cancel = func() error { return killTree(shell.Process) }
	// A child the command left behind can hold the output open.
	shell.WaitDelay = time.Second
	started := time.Now()
	err := shell.Run()
	run.spent = time.Since(started)
	if shell.Process != nil {
		killLeftovers(shell.Process)
	}
	switch {
	case asked.Err() != nil:
		run.outcome = interrupted
	case limited.Err() != nil:
		run.outcome = timedOut
	case shell.ProcessState == nil:
		run.outcome, run.detail = notStarted, err.Error()
	case err == nil || errors.Is(err, exec.ErrWaitDelay):
		run.outcome = passed
	case shell.ProcessState.ExitCode() == exitNotFound || shell.ProcessState.ExitCode() == exitNotExecutable:
		run.outcome, run.detail = notStarted, run.lastLines(1)
	default:
		run.outcome, run.detail = failed, shell.ProcessState.String()
	}
	return run
}
