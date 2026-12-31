package proc

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/AviK0928/seedflake/internal/adapter"
)

// runShell runs a shell script in a new folder, which it also returns.
func runShell(t *testing.T, ctx context.Context, timeout time.Duration, script string) (string, adapter.ProcResult, error) {
	t.Helper()
	dir := t.TempDir()
	cmd := adapter.Command{Path: "sh", Args: []string{"-c", script}, Dir: dir, Env: []string{"GREETING=hello"}}
	result, err := Run(ctx, cmd, options(dir, timeout))
	return dir, result, err
}

func options(dir string, timeout time.Duration) Options {
	return Options{
		Timeout:    timeout,
		StdoutPath: filepath.Join(dir, "stdout"),
		StderrPath: filepath.Join(dir, "stderr"),
		MaxOutput:  1000,
	}
}

func TestRunRecordsOutputAndExitCode(t *testing.T) {
	_, got, err := runShell(t, t.Context(), time.Minute, `echo "out $GREETING"; echo err >&2; exit 3`)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got.ExitCode != 3 || got.TimedOut || got.Truncated {
		t.Errorf("got %+v, want exit code 3, not timed out, not truncated", got)
	}
	if out := read(t, got.StdoutPath); out != "out hello\n" {
		t.Errorf("stdout = %q", out)
	}
	if out := read(t, got.StderrPath); out != "err\n" {
		t.Errorf("stderr = %q", out)
	}
}

func TestRunUnknownProgram(t *testing.T) {
	dir := t.TempDir()
	cmd := adapter.Command{Path: "no-such-program", Dir: dir}
	if _, err := Run(t.Context(), cmd, options(dir, time.Minute)); !errors.Is(err, exec.ErrNotFound) {
		t.Errorf("error = %v, want exec.ErrNotFound", err)
	}
}

func TestRunLimitsOutput(t *testing.T) {
	// 5000 bytes, with a limit of 1000. The command must still run to the end.
	_, got, err := runShell(t, t.Context(), time.Minute, `printf '%05000d' 0; touch finished`)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !got.Truncated || got.ExitCode != 0 {
		t.Errorf("Truncated = %t, ExitCode = %d, want true, 0", got.Truncated, got.ExitCode)
	}
	if size := len(read(t, got.StdoutPath)); size != 1000 {
		t.Errorf("saved %d bytes, want 1000", size)
	}
	read(t, filepath.Join(filepath.Dir(got.StdoutPath), "finished"))
}

// In each script a parent starts a child and writes the child's process ID to
// the file "child". Whatever the child does, it must be dead when Run returns.
func TestRunLeavesNoChildBehind(t *testing.T) {
	const timeout = time.Second
	tests := []struct {
		name         string
		script       string
		wantTimedOut bool
		minTime      time.Duration // the least time that Run should take
	}{
		{
			name:         "timeout",
			script:       `sleep 300 & echo $! > child; wait`,
			wantTimedOut: true,
			minTime:      timeout,
		},
		{
			name:         "timeout, child ignores SIGTERM",
			script:       `(trap "" TERM; while :; do sleep 0.1; done) & echo $! > child; wait`,
			wantTimedOut: true,
			minTime:      timeout + killDelay,
		},
		{
			name:         "timeout, child ignores SIGTERM and closes its output",
			script:       `(trap "" TERM; while :; do sleep 0.1; done) >/dev/null 2>&1 & echo $! > child; wait`,
			wantTimedOut: true,
			minTime:      timeout + killDelay,
		},
		{
			name:   "normal exit with a child still in the background",
			script: `sleep 300 >/dev/null 2>&1 & echo $! > child`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			start := time.Now()
			dir, got, err := runShell(t, t.Context(), timeout, tt.script)
			took := time.Since(start)
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
			if got.TimedOut != tt.wantTimedOut {
				t.Errorf("TimedOut = %t, want %t", got.TimedOut, tt.wantTimedOut)
			}
			if took < tt.minTime || took > 30*time.Second {
				t.Errorf("Run took %s, want at least %s and nowhere near 300s", took, tt.minTime)
			}
			checkDead(t, strings.TrimSpace(read(t, filepath.Join(dir, "child"))))
		})
	}
}

// As Gradle does, the command starts a process in a group of its own and writes
// down which group that is.
func TestRunEndsTheGroupsInGroupFile(t *testing.T) {
	const start = "set -m; sleep 300 & echo $! > groups; "
	tests := []struct {
		name    string
		script  string
		timeout time.Duration
	}{
		{"command ends", start, time.Minute},
		{"command is stopped", start + "sleep 300", time.Second},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			// bash, because "set -m" gives background jobs their own group there,
			// also without a terminal.
			cmd := adapter.Command{Path: "bash", Args: []string{"-c", tt.script}, Dir: dir, GroupFile: filepath.Join(dir, "groups")}
			if _, err := Run(t.Context(), cmd, options(dir, tt.timeout)); err != nil {
				t.Fatal(err)
			}
			pid := strings.TrimSpace(read(t, cmd.GroupFile))
			// A state of Z is a zombie: dead, but not yet noticed by its parent.
			out, _ := exec.Command("ps", "-o", "stat=", "-p", pid).Output()
			if state := strings.TrimSpace(string(out)); state != "" && !strings.HasPrefix(state, "Z") {
				t.Errorf("process %s is still running (state %s)", pid, state)
			}
		})
	}
}

func TestOtherGroupsIgnoresDangerousIDs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "groups")
	if err := os.WriteFile(path, []byte("0\n1\n-1\n-5\nx\n42\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := otherGroups(path); !slices.Equal(got, []int{42}) {
		t.Errorf("groups = %v, want only 42", got)
	}
}

func TestRunGivesProcessesTimeToCleanUp(t *testing.T) {
	dir, _, err := runShell(t, t.Context(), time.Second,
		`trap 'sleep 0.3; touch cleaned; exit' TERM; sleep 300 & wait`)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	read(t, filepath.Join(dir, "cleaned"))
}

func TestRunStopsWhenCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	time.AfterFunc(time.Second, cancel)

	dir, _, err := runShell(t, ctx, time.Minute, `sleep 300 & echo $! > child; wait`)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want context.Canceled", err)
	}
	checkDead(t, strings.TrimSpace(read(t, filepath.Join(dir, "child"))))
}

// checkDead fails the test if the process is running. It asks ps, because a
// dead process whose parent has not noticed yet (a zombie, state Z) still has a
// process ID.
func checkDead(t *testing.T, pid string) {
	t.Helper()
	if pid == "" {
		t.Fatal("no process ID was recorded")
	}
	out, _ := exec.Command("ps", "-o", "stat=", "-p", pid).Output()
	if state := strings.TrimSpace(string(out)); state != "" && !strings.HasPrefix(state, "Z") {
		t.Errorf("process %s is still running (state %s)", pid, state)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
