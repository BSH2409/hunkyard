//go:build windows

package discussion

import "os/exec"

func StopWithChildren(command *exec.Cmd) {}
