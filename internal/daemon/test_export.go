package daemon

import (
	"os"
	"os/exec"
)

func NewProcessGroupForTest() (*ProcessGroup, error) {
	return newProcessGroup()
}

type ProcessGroup = processGroup

func ProcessExists(proc *os.Process) bool {
	return processExists(proc)
}

func (g *ProcessGroup) Close() {
	g.close()
}

func (g *ProcessGroup) StartInGroup(cmd *exec.Cmd) error {
	return g.startInGroup(cmd)
}

func (g *ProcessGroup) KillAll() {
	g.killAll()
}
