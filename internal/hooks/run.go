package hooks

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"time"

	"github.com/BSH2409/hunkyard/internal/procgroup"
)

const DefaultTimeout = 60 * time.Second

type Input struct {
	Stdin   []byte
	Env     map[string]string
	Dir     string
	Timeout time.Duration
}

type Output struct {
	Stdout   []byte
	Stderr   []byte
	ExitCode int
}

// Hook stdout/stderr are NOT forwarded to the blocking hunkyard client's
// stdout (that channel carries the agent prompt). A non-zero exit or timeout
// returns an error so the caller can log a warning, but finish is never
// blocked by a hook failure.
func Run(ctx context.Context, ec ExecutableCommand, in Input) (*Output, error) {
	if ec.Kind != "inline" && ec.Kind != "file" {
		return nil, fmt.Errorf("unknown hook kind %q", ec.Kind)
	}

	ctx, cancel := buildCtx(ctx, in)
	if cancel != nil {
		defer cancel()
	}

	var cmd *exec.Cmd
	if ec.Kind == "file" {
		cmd = exec.CommandContext(ctx, ec.Arg)
	} else {
		name, args := inlineShell(ec.Arg)
		cmd = exec.CommandContext(ctx, name, args...)
	}

	procgroup.KillOnCancel(cmd)
	// After a timeout, stop waiting for output a leftover child still holds.
	cmd.WaitDelay = time.Second
	cmd.Stdin = bytes.NewReader(in.Stdin)
	if in.Dir != "" {
		cmd.Dir = in.Dir
	}
	cmd.Env = mergeEnv(in.Env)

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	out := &Output{
		Stdout: stdout.Bytes(),
		Stderr: stderr.Bytes(),
	}
	if cmd.ProcessState != nil {
		out.ExitCode = cmd.ProcessState.ExitCode()
	}

	switch {
	case err == nil:
		return out, nil
	case isTimeout(ctx, err):
		return out, fmt.Errorf("hook %s timed out after %s", ec.Hook, timeoutFor(in))
	default:
		return out, fmt.Errorf("hook %s exited %d: %w", ec.Hook, out.ExitCode, err)
	}
}

func inlineShell(command string) (name string, args []string) {
	if runtime.GOOS == "windows" {
		return "cmd", []string{"/c", command}
	}
	return "sh", []string{"-c", command}
}

func buildCtx(ctx context.Context, in Input) (context.Context, context.CancelFunc) {
	if in.Timeout < 0 {
		if ctx == nil {
			return context.Background(), nil
		}
		return ctx, nil
	}
	d := in.Timeout
	if d == 0 {
		d = DefaultTimeout
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithTimeout(ctx, d)
}

func timeoutFor(in Input) time.Duration {
	if in.Timeout > 0 {
		return in.Timeout
	}
	return DefaultTimeout
}

func isTimeout(ctx context.Context, err error) bool {
	if err == nil {
		return false
	}
	if ctx != nil && ctx.Err() == context.DeadlineExceeded {
		return true
	}
	return errors.Is(err, context.DeadlineExceeded)
}

func mergeEnv(extra map[string]string) []string {
	env := os.Environ()
	for k, v := range extra {
		env = append(env, k+"="+v)
	}
	return env
}
