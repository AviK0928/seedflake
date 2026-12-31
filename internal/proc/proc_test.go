package proc

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/AviK0928/seedflake/internal/adapter"
)

func TestRunRecordsOutputAndExitCode(t *testing.T) {
	dir := t.TempDir()
	cmd := adapter.Command{
		Path: "sh",
		Args: []string{"-c", `echo "out $GREETING"; echo err >&2; exit 3`},
		Env:  []string{"GREETING=hello"},
		Dir:  dir,
	}

	got, err := Run(context.Background(), cmd, filepath.Join(dir, "out"), filepath.Join(dir, "err"))
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got.ExitCode != 3 {
		t.Errorf("ExitCode = %d, want 3", got.ExitCode)
	}
	checkFile(t, got.StdoutPath, "out hello\n")
	checkFile(t, got.StderrPath, "err\n")
}

func TestRunUnknownProgram(t *testing.T) {
	dir := t.TempDir()
	cmd := adapter.Command{Path: "no-such-program", Dir: dir}

	_, err := Run(context.Background(), cmd, filepath.Join(dir, "out"), filepath.Join(dir, "err"))
	if !errors.Is(err, exec.ErrNotFound) {
		t.Errorf("error = %v, want exec.ErrNotFound", err)
	}
}

func TestRunStopsWhenCancelled(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	cmd := adapter.Command{Path: "sleep", Args: []string{"60"}, Dir: dir}

	_, err := Run(ctx, cmd, filepath.Join(dir, "out"), filepath.Join(dir, "err"))
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("error = %v, want context.DeadlineExceeded", err)
	}
}

// Stopping only the command would leave the processes it started running.
func TestRunStopsBackgroundProcesses(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	script := "(sleep 1; touch survived) & wait"
	cmd := adapter.Command{Path: "sh", Args: []string{"-c", script}, Dir: dir}

	if _, err := Run(ctx, cmd, filepath.Join(dir, "out"), filepath.Join(dir, "err")); err == nil {
		t.Fatal("got no error from a cancelled command")
	}
	time.Sleep(1500 * time.Millisecond)
	if _, err := os.Stat(filepath.Join(dir, "survived")); err == nil {
		t.Error("a background process was still running after Run returned")
	}
}

func checkFile(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Errorf("%s = %q, want %q", filepath.Base(path), got, want)
	}
}
