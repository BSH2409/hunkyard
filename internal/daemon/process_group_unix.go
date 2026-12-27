//go:build !windows

package daemon

import "os/exec"

// A no-op on Unix: SIGTERM to the daemon brings the whole session down, and
// child git/gh processes complete fast enough that t.TempDir cleanup never
// collides with their cwd handles.
type processGroup struct{}

func newProcessGroup() (*processGroup, error) { return &processGroup{}, nil }

func (g *processGroup) startInGroup(cmd *exec.Cmd) error { return cmd.Start() }

func (g *processGroup) killAll() {}

func (g *processGroup) close() {}
