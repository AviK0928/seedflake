// Package proc runs one external command, together with everything that the
// command starts, and makes sure that nothing is left running afterwards.
package proc

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/AviK0928/seedflake/internal/adapter"
)

const (
	// killDelay is how long processes get to exit after SIGTERM before they are
	// killed with SIGKILL.
	killDelay = 2 * time.Second

	// MaxOutput is a sensible Options.MaxOutput: enough for hundreds of
	// thousands of lines, and small enough not to fill a disk.
	MaxOutput = 100 << 20
)

// Options says how to run a command.
type Options struct {
	// Timeout is how long the command may run. It must be more than 0.
	Timeout time.Duration

	// StdoutPath and StderrPath are the files to write the output to.
	StdoutPath string
	StderrPath string

	// MaxOutput is the most bytes to keep of each output. The command can print
	// more, but the rest is dropped.
	MaxOutput int64
}

// Run runs cmd until it ends or reaches its time limit.
//
// The command gets its own process group. When Run returns, every process in
// that group is dead, including any that the command left in the background. The
// same holds for the groups in cmd.GroupFile.
//
// A command that fails or times out is not an error: the result says so. An
// error means that the command could not be run, or that ctx was cancelled.
func Run(ctx context.Context, cmd adapter.Command, opts Options) (adapter.ProcResult, error) {
	stdout, err := newOutput(opts.StdoutPath, opts.MaxOutput)
	if err != nil {
		return adapter.ProcResult{}, err
	}
	defer stdout.file.Close()
	stderr, err := newOutput(opts.StderrPath, opts.MaxOutput)
	if err != nil {
		return adapter.ProcResult{}, err
	}
	defer stderr.file.Close()

	runCtx, cancel := context.WithTimeout(ctx, opts.Timeout)
	defer cancel()
	c := exec.CommandContext(runCtx, cmd.Path, cmd.Args...)
	c.Dir = cmd.Dir
	c.Env = append(c.Environ(), cmd.Env...)
	c.Stdout = stdout
	c.Stderr = stderr

	// A process group of its own lets us signal everything the command started.
	// It also keeps the terminal from sending Ctrl-C straight to the tests,
	// which would look like tests failing.
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	// Cancel runs when runCtx ends, by timeout or by ctx being cancelled.
	var stoppedAt time.Time
	c.Cancel = func() error {
		stoppedAt = time.Now()
		for _, id := range otherGroups(cmd.GroupFile) {
			_ = signalGroup(id, syscall.SIGTERM)
		}
		return signalGroup(c.Process.Pid, syscall.SIGTERM)
	}
	// After this delay, exec kills the command itself. It also stops waiting for
	// output from background processes that still hold the pipes open.
	c.WaitDelay = killDelay

	start := time.Now()
	runErr := c.Run()
	duration := time.Since(start)

	stopped := !stoppedAt.IsZero()
	if c.Process != nil {
		// The command is gone, but processes it started may not be.
		endGroup(c.Process.Pid, graceLeft(stopped, stoppedAt, 0))
		for _, id := range otherGroups(cmd.GroupFile) {
			// These can need a moment to end after the command did, also when all
			// went well.
			endGroup(id, graceLeft(stopped, stoppedAt, killDelay))
		}
	}

	if ctx.Err() != nil {
		return adapter.ProcResult{}, ctx.Err()
	}
	if err := errors.Join(stdout.err, stderr.err); err != nil {
		return adapter.ProcResult{}, fmt.Errorf("save output: %w", err)
	}
	if c.ProcessState == nil {
		return adapter.ProcResult{}, fmt.Errorf("run %s: %w", cmd.Path, runErr)
	}
	// From here on runErr only repeats what the result says.
	return adapter.ProcResult{
		ExitCode:   c.ProcessState.ExitCode(),
		TimedOut:   stopped,
		Truncated:  stdout.truncated || stderr.truncated,
		Duration:   duration,
		StdoutPath: opts.StdoutPath,
		StderrPath: opts.StderrPath,
	}, nil
}

// graceLeft returns how much longer a group may take to exit by itself: the rest
// of killDelay if it was told to stop, and otherwise normal.
func graceLeft(stopped bool, stoppedAt time.Time, normal time.Duration) time.Duration {
	if stopped {
		return killDelay - time.Since(stoppedAt)
	}
	return normal
}

// otherGroups returns the process group IDs in the file at path. It returns none
// if there is no file: the command did not get far enough to write it.
func otherGroups(path string) []int {
	if path == "" {
		return nil
	}
	content, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var ids []int
	for _, field := range strings.Fields(string(content)) {
		// Never 0 or 1: a signal to "group 0" goes to seedflake itself, and one to
		// "group 1" goes to every process of the user.
		if id, err := strconv.Atoi(field); err == nil && id > 1 {
			ids = append(ids, id)
		}
	}
	return ids
}

// signalGroup sends sig to every process in a group. A negative number means
// "the group with this ID", and a group's ID is its first process's ID.
func signalGroup(id int, sig syscall.Signal) error {
	return syscall.Kill(-id, sig)
}

// endGroup returns once the group is empty. It waits up to grace for the
// processes to exit by themselves and then kills them.
func endGroup(id int, grace time.Duration) {
	if waitForGroup(id, grace) {
		return
	}
	_ = signalGroup(id, syscall.SIGKILL)
	// Nothing can ignore SIGKILL, but it does not take effect instantly.
	waitForGroup(id, time.Second)
}

// waitForGroup waits until the group is empty, for at most limit. It reports
// whether the group is empty.
func waitForGroup(id int, limit time.Duration) bool {
	deadline := time.Now().Add(limit)
	for {
		// Signal 0 sends nothing. It only checks that there is something to
		// send to.
		if signalGroup(id, 0) != nil {
			return true
		}
		if !time.Now().Before(deadline) {
			return false
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// output is an io.Writer that saves the first bytes it gets to a file and drops
// the rest.
type output struct {
	file      *os.File
	room      int64 // bytes that may still be written
	truncated bool
	err       error
}

func newOutput(path string, limit int64) (*output, error) {
	file, err := os.Create(path)
	if err != nil {
		return nil, fmt.Errorf("create output file: %w", err)
	}
	return &output{file: file, room: limit}, nil
}

// Write always reports success. An error would stop exec from reading the pipe,
// and the command would then block or fail because of us.
func (o *output) Write(p []byte) (int, error) {
	keep := p
	if int64(len(keep)) > o.room {
		keep = keep[:o.room]
		o.truncated = true
	}
	if o.err == nil {
		_, o.err = o.file.Write(keep)
	}
	o.room -= int64(len(keep))
	return len(p), nil
}
