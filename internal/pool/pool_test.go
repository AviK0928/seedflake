package pool

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AviK0928/seedflake/internal/adapter"
	"github.com/AviK0928/seedflake/internal/workspace"
)

// script is an adapter that runs a shell script. In the script, $RUN is the
// run's index. The run is broken if the script fails. Otherwise each word that
// the script prints becomes a passed test, with the word as its name.
type script string

func (script) Name() string                  { return "script" }
func (script) Detect(string) bool            { return true }
func (script) Prepare(adapter.RunSpec) error { return nil }

func (s script) Command(run adapter.RunSpec) (adapter.Command, error) {
	return adapter.Command{
		Path: "sh",
		Args: []string{"-c", string(s)},
		Env:  []string{fmt.Sprintf("RUN=%d", run.Index)},
		Dir:  run.Workspace,
	}, nil
}

func (script) Parse(_ adapter.RunSpec, out adapter.ProcResult) (adapter.RunResult, error) {
	stdout, err := os.ReadFile(out.StdoutPath)
	if err != nil {
		return adapter.RunResult{}, err
	}
	if strings.Contains(string(stdout), "unreadable") {
		return adapter.RunResult{}, errors.New("cannot read this")
	}
	result := adapter.RunResult{Broken: out.ExitCode != 0, BrokenOutput: string(stdout)}
	for _, word := range strings.Fields(string(stdout)) {
		result.Tests = append(result.Tests, adapter.TestResult{
			ID:     adapter.TestID{Name: word},
			Status: adapter.StatusPassed,
		})
	}
	return result, nil
}

func (script) WriteLog(w io.Writer, _ adapter.RunSpec, out adapter.ProcResult) error {
	stdout, err := os.ReadFile(out.StdoutPath)
	if err != nil {
		return err
	}
	_, err = w.Write(stdout)
	return err
}

// newOptions copies an empty project for the given number of workers.
func newOptions(t *testing.T, s script, workers, runs int) Options {
	t.Helper()
	project := t.TempDir()
	copies, err := workspace.Create(t.Context(), project, workers)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := copies.Remove(); err != nil {
			t.Error(err)
		}
	})
	return Options{
		Adapter:    s,
		ProjectDir: project,
		Copies:     copies,
		Runs:       runs,
		Seed:       100,
		Timeout:    time.Minute,
	}
}

func TestRunDoesEveryRunOnce(t *testing.T) {
	// Later runs are quicker, so they finish out of order.
	opts := newOptions(t, `sleep 0.0$((9 - RUN % 10))`, 4, 20)
	calls := 0
	opts.OnRun = func(adapter.Run) { calls++ }

	runs, err := Run(t.Context(), opts)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(runs) != 20 || calls != 20 {
		t.Fatalf("got %d runs and %d calls to OnRun, want 20 of each", len(runs), calls)
	}
	for i, run := range runs {
		if run.Spec.Index != i || run.Spec.Seed != 100+int64(i) {
			t.Errorf("runs[%d] has index %d and seed %d", i, run.Spec.Index, run.Spec.Seed)
		}
	}
}

// Each run makes a folder called "busy" and removes it at the end. mkdir fails
// if the folder exists, so two runs at once in one folder would be broken.
func TestRunGivesEachWorkerItsOwnFolder(t *testing.T) {
	const workers = 4
	opts := newOptions(t, `mkdir busy || exit 1; pwd; touch leftover; sleep 0.05; rmdir busy`, workers, 24)

	runs, err := Run(t.Context(), opts)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	used := map[string]bool{}
	for _, run := range runs {
		if run.Result.Broken {
			t.Errorf("run %d shared its folder with another run", run.Spec.Index)
			continue
		}
		used[run.Result.Tests[0].ID.Name] = true
	}
	if len(used) != workers {
		t.Errorf("runs used %d folders, want %d", len(used), workers)
	}
	for dir := range used {
		if !slices.Contains(opts.Copies.Copies, dir) {
			t.Errorf("a run used %s, which is not one of the copies", dir)
		}
	}
	if entries, err := os.ReadDir(opts.ProjectDir); err != nil || len(entries) > 0 {
		t.Errorf("the user's project was changed: %v, %v", entries, err)
	}
}

func TestRunStopsWhenTheFirstRunIsBroken(t *testing.T) {
	runs, err := Run(t.Context(), newOptions(t, `exit 1`, 2, 5))
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(runs) != 1 || !runs[0].Result.Broken {
		t.Errorf("got %d runs, want only the broken one", len(runs))
	}
}

func TestRunContinuesWhenALaterRunGoesWrong(t *testing.T) {
	// Run 2 is broken, and the results of run 3 cannot be read.
	runs, err := Run(t.Context(), newOptions(t, `[ $RUN = 3 ] && echo unreadable; [ $RUN != 2 ]`, 2, 8))
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	var broken []int
	for _, run := range runs {
		if run.Result.Broken {
			broken = append(broken, run.Spec.Index)
		}
	}
	if len(runs) != 8 || !slices.Equal(broken, []int{2, 3}) {
		t.Errorf("got %d runs, broken: %v; want 8, broken: [2 3]", len(runs), broken)
	}
	if got, want := runs[3].Result.BrokenReason, "read results: cannot read this"; got != want {
		t.Errorf("BrokenReason = %q, want %q", got, want)
	}
}

func TestRunSavesLogsOfFailedRunsOnly(t *testing.T) {
	opts := newOptions(t, `pwd; [ $RUN != 2 ] && [ $RUN != 4 ]`, 2, 6)
	var mu sync.Mutex // SaveLog is called by several workers
	logs := map[int]string{}
	opts.SaveLog = func(run adapter.RunSpec, write func(io.Writer) error) (string, error) {
		if run.Index == 4 {
			return "", errors.New("disk full")
		}
		var b strings.Builder
		err := write(&b)
		mu.Lock()
		defer mu.Unlock()
		logs[run.Index] = b.String()
		return "the log", err
	}

	runs, err := Run(t.Context(), opts)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(logs) != 1 || !strings.Contains(logs[2], filepath.Base(opts.ProjectDir)) {
		t.Errorf("saved logs %v, want only the one of run 2", logs)
	}
	if runs[2].Log != "the log" || runs[3].Log != "" || runs[4].Log != "" {
		t.Errorf("Log of runs 2, 3, 4 = %q, %q, %q", runs[2].Log, runs[3].Log, runs[4].Log)
	}
	if notes := runs[4].Result.Notes; len(notes) != 1 || !strings.Contains(notes[0], "disk full") {
		t.Errorf("Notes = %q, want one about the full disk", notes)
	}
	// Texts must name the user's folder and not the temporary copy.
	if got, want := runs[2].Result.BrokenOutput, opts.ProjectDir+"\n"; got != want {
		t.Errorf("BrokenOutput = %q, want %q", got, want)
	}
}

func TestRunRecordsTimeouts(t *testing.T) {
	opts := newOptions(t, `[ $RUN != 1 ] || sleep 300`, 2, 3)
	opts.Timeout = 2 * time.Second

	runs, err := Run(t.Context(), opts)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	for i, want := range []bool{false, true, false} {
		if runs[i].TimedOut != want {
			t.Errorf("runs[%d].TimedOut = %t, want %t", i, runs[i].TimedOut, want)
		}
	}
}

func TestRunCancelled(t *testing.T) {
	temp := t.TempDir()
	t.Setenv("TMPDIR", temp)
	before := runtime.NumGoroutine()

	// The first ten runs are quick. The rest would take five minutes.
	project := t.TempDir()
	copies, err := workspace.Create(t.Context(), project, 3)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	calls := 0
	runs, err := Run(ctx, Options{
		Adapter:    script(`[ $RUN -lt 10 ] || sleep 300`),
		ProjectDir: project,
		Copies:     copies,
		Runs:       100,
		Timeout:    time.Hour,
		OnRun: func(adapter.Run) {
			if calls++; calls == 4 {
				// Meanwhile the workers finish more runs and wait to hand them
				// over. Those must be received, or the workers wait for ever.
				time.Sleep(300 * time.Millisecond)
				cancel()
			}
		},
	})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want context.Canceled", err)
	}
	if len(runs) != calls || calls < 4 || calls > 10 {
		t.Errorf("got %d runs and %d calls to OnRun, want the same number, from 4 to 10", len(runs), calls)
	}
	if err := copies.Remove(); err != nil {
		t.Error(err)
	}

	checkGoroutines(t, before)
	left, err := filepath.Glob(filepath.Join(temp, "*"))
	if err != nil || len(left) > 0 {
		t.Errorf("left in the temporary folder: %v, %v", left, err)
	}
}

// checkGoroutines fails the test if there are more goroutines than before. It
// waits a little, because a goroutine needs a moment to end after its last
// statement.
func checkGoroutines(t *testing.T, before int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for runtime.NumGoroutine() > before {
		if time.Now().After(deadline) {
			stacks := make([]byte, 1<<20)
			stacks = stacks[:runtime.Stack(stacks, true)]
			t.Fatalf("%d goroutines, want %d:\n%s", runtime.NumGoroutine(), before, stacks)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
