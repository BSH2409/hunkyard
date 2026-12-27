package main

import (
	"fmt"
	"os/exec"
	"strings"
	"time"
)

const slowGitStatus = 500 * time.Millisecond

var gitStatusTimer = func(dir string) (time.Duration, bool) {
	start := time.Now()
	if err := exec.Command("git", "-C", dir, "status", "--porcelain", "-uall").Run(); err != nil {
		return 0, false
	}
	return time.Since(start), true
}

func untrackedCacheHint(dir string) string {
	elapsed, ok := gitStatusTimer(dir)
	if !ok || elapsed <= slowGitStatus {
		return ""
	}
	out, _ := exec.Command("git", "-C", dir, "config", "--bool", "core.untrackedCache").Output()
	if strings.TrimSpace(string(out)) == "true" {
		return ""
	}
	return fmt.Sprintf("Tip: git status took %d ms here. Speed up reviews with:\n     git config core.untrackedCache true\n", elapsed.Milliseconds())
}
