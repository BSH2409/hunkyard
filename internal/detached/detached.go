// Package detached starts processes that outlive the terminal or the agent
// session that started them.
package detached

import "os/exec"

func Start(command *exec.Cmd) error {
	separate(command)
	if err := command.Start(); err != nil {
		return err
	}
	return command.Process.Release()
}
