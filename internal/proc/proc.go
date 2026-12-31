// Package proc runs one external command and records how it ended.
package proc

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"time"

	"github.com/AviK0928/seedflake/internal/adapter"
)

// killDelay is how long a cancelled command gets to exit before it is killed.
const killDelay = 2 * time.Second

// Run runs cmd to completion and writes its output to the two files. A command
// that fails is not an error: its exit code is in the result. An error means
// that the command could not be run, or that ctx was cancelled first.
func Run(ctx context.Context, cmd adapter.Command, stdoutPath, stderrPath string) (adapter.ProcResult, error) {
	// Files, not pipes: with pipes, Wait would also wait for any background
	// process that the tests left running.
	stdout, err := os.Create(stdoutPath)
	if err != nil {
		return adapter.ProcResult{}, fmt.Errorf("create output file: %w", err)
	}
	defer stdout.Close()
	stderr, err := os.Create(stderrPath)
	if err != nil {
		return adapter.ProcResult{}, fmt.Errorf("create output file: %w", err)
	}
	defer stderr.Close()

	c := exec.CommandContext(ctx, cmd.Path, cmd.Args...)
	c.Dir = cmd.Dir
	c.Env = append(c.Environ(), cmd.Env...)
	c.Stdout = stdout
	c.Stderr = stderr

	// Put the command and everything it starts in a process group of its own.
	// That lets us stop all of it, and keeps the terminal from sending Ctrl-C
	// straight to the tests, which would look like tests failing.
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	c.Cancel = func() error { return signalGroup(c, syscall.SIGTERM) }
	c.WaitDelay = killDelay

	start := time.Now()
	err = c.Run()
	duration := time.Since(start)

	if ctx.Err() != nil {
		if c.Process != nil {
			// WaitDelay kills only the command itself. Kill whatever is left of
			// its group; if nothing is left, this does nothing.
			_ = signalGroup(c, syscall.SIGKILL)
		}
		return adapter.ProcResult{}, ctx.Err()
	}
	var exitErr *exec.ExitError
	if err != nil && !errors.As(err, &exitErr) {
		return adapter.ProcResult{}, fmt.Errorf("run %s: %w", cmd.Path, err)
	}
	return adapter.ProcResult{
		ExitCode:   c.ProcessState.ExitCode(),
		Duration:   duration,
		StdoutPath: stdoutPath,
		StderrPath: stderrPath,
	}, nil
}

// signalGroup sends sig to every process in the command's group. The group's ID
// is the command's process ID, and a negative number means "the whole group".
func signalGroup(c *exec.Cmd, sig syscall.Signal) error {
	return syscall.Kill(-c.Process.Pid, sig)
}
