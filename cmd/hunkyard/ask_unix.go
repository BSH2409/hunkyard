//go:build !windows

package main

import (
	"bufio"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
	"golang.org/x/term"
)

// answerWait bounds how long an update waits for someone who has left.
const answerWait = 2 * time.Minute

// askInForeground asks a [Y/n] question from `_post-update`. The updater runs
// that in a process group of its own, so that Ctrl+C cannot stop it half-way,
// and such a group may not read the terminal: it takes the foreground for the
// question and gives it back. Ctrl+C and Ctrl+D answer no. Without a terminal,
// or when the update runs in the background, nobody is asked.
func askInForeground(question string) (yes, answered bool) {
	if os.Getenv("CI") != "" || !term.IsTerminal(int(os.Stdout.Fd())) {
		return false, false
	}
	terminal, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return false, false
	}
	fd := int(terminal.Fd())
	foreground, err := unix.IoctlGetInt(fd, unix.TIOCGPGRP)
	updater, parentErr := unix.Getpgid(os.Getppid())
	if err != nil || parentErr != nil || foreground != updater {
		return false, false
	}
	// Ctrl+Z would stop this process alone, and the shell would not notice.
	signal.Ignore(syscall.SIGTTOU, syscall.SIGTSTP)
	defer signal.Reset(syscall.SIGTTOU, syscall.SIGTSTP)
	if unix.IoctlSetPointerInt(fd, unix.TIOCSPGRP, unix.Getpgrp()) != nil {
		return false, false
	}
	defer func() { _ = unix.IoctlSetPointerInt(fd, unix.TIOCSPGRP, updater) }()
	interrupted := make(chan os.Signal, 1)
	signal.Notify(interrupted, os.Interrupt)
	defer signal.Stop(interrupted)

	fmt.Fprint(terminal, question)
	accepted := make(chan bool, 1)
	go func() {
		answer, err := bufio.NewReader(terminal).ReadString('\n')
		accepted <- err == nil && isYes(answer)
	}()
	select {
	case yes = <-accepted:
		return yes, true
	case <-interrupted:
		fmt.Fprintln(terminal)
		return false, true
	case <-time.After(answerWait):
		fmt.Fprintln(terminal)
		return false, false
	}
}
