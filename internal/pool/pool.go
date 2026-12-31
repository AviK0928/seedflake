// Package pool runs a test suite many times, several runs at once.
//
// Run uses these goroutines:
//
//	feeder     sends the run numbers on jobs, then closes jobs
//	workers    receive from jobs, do the run, send it on results
//	closer     waits for every worker to end, then closes results
//	collector  Run itself: receives from results until it is closed
//
// Each channel is closed by the side that sends on it, once nothing more can be
// sent, because sending on a closed channel panics. jobs has one sender, so the
// feeder closes it. results has many, and none of them can know that it is the
// last, so a separate goroutine waits for them all.
package pool

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/AviK0928/seedflake/internal/adapter"
	"github.com/AviK0928/seedflake/internal/proc"
	"github.com/AviK0928/seedflake/internal/workspace"
)

// Options says what to run.
type Options struct {
	Adapter    adapter.Adapter
	ProjectDir string         // the user's own folder, which is never written to
	Copies     *workspace.Set // one worker is started for each copy
	Target     string
	Runs       int
	Seed       int64 // run i, counting from 0, uses Seed+i
	Timeout    time.Duration

	// OnRun is called after each run finishes, in the order they finish. Calls
	// never overlap. It may be nil.
	OnRun func(adapter.Run)

	// SaveLog keeps the log of a run in which something failed. It gets a
	// function that writes the log, and returns the log's path. Workers call it
	// at the same time. It may be nil.
	SaveLog func(run adapter.RunSpec, write func(io.Writer) error) (string, error)
}

// Run runs the suite opts.Runs times and returns the finished runs, sorted by
// index. All its goroutines and processes have ended when it returns.
//
// The first run happens alone, as a check. If it is broken, Run returns only
// that run, because repeating a build that fails would waste the user's time.
// After that, a run that goes wrong is recorded as broken and does not affect
// the others.
//
// If ctx is cancelled, Run stops the runs in progress and returns the ones that
// had finished, together with ctx's error.
func Run(ctx context.Context, opts Options) ([]adapter.Run, error) {
	var finished []adapter.Run
	record := func(run adapter.Run) {
		finished = append(finished, run)
		if opts.OnRun != nil {
			opts.OnRun(run)
		}
	}

	first, err := runOnce(ctx, opts, opts.Copies.Copies[0], 0)
	if err != nil {
		return nil, fmt.Errorf("first run: %w", err)
	}
	record(first)
	if first.Result.Broken {
		return finished, nil
	}

	jobs := make(chan int)
	results := make(chan adapter.Run)

	go feed(ctx, jobs, 1, opts.Runs)

	var workers sync.WaitGroup
	for _, dir := range opts.Copies.Copies {
		workers.Go(func() { work(ctx, opts, dir, jobs, results) })
	}
	go func() {
		workers.Wait()
		close(results)
	}()

	// This loop never stops early, so a worker can always send its result.
	for run := range results {
		record(run)
	}

	slices.SortFunc(finished, func(a, b adapter.Run) int {
		return cmp.Compare(a.Spec.Index, b.Spec.Index)
	})
	if len(finished) < opts.Runs {
		return finished, ctx.Err() // only cancelling makes a run go missing
	}
	return finished, nil
}

// feed sends the numbers from first up to, but not including, end. It closes
// jobs when it is done or when ctx is cancelled, which tells the workers to
// stop.
func feed(ctx context.Context, jobs chan<- int, first, end int) {
	defer close(jobs)
	for i := first; i < end; i++ {
		select {
		case jobs <- i:
		case <-ctx.Done():
			return
		}
	}
}

// work does runs in the folder dir until jobs is closed. Only this worker uses
// dir, so its runs never overlap with others in the same folder.
func work(ctx context.Context, opts Options, dir string, jobs <-chan int, results chan<- adapter.Run) {
	for index := range jobs {
		run, err := runOnce(ctx, opts, dir, index)
		if err != nil && ctx.Err() != nil {
			continue // stopped half-way, so it says nothing about the tests
		}
		if err != nil {
			run.Result = adapter.RunResult{Broken: true, BrokenReason: err.Error()}
		}
		results <- run
	}
}

// runOnce does one run in the folder dir. The Run it returns has its Spec even
// when there is an error.
func runOnce(ctx context.Context, opts Options, dir string, index int) (adapter.Run, error) {
	run := adapter.Run{Spec: adapter.RunSpec{
		Index:      index,
		Seed:       opts.Seed + int64(index),
		ProjectDir: opts.ProjectDir,
		Workspace:  dir,
		Target:     opts.Target,
		Timeout:    opts.Timeout,
	}}
	runDir, err := opts.Copies.RunDir(index)
	if err != nil {
		return run, err
	}
	// Free the space now. If this fails, removing the whole set will retry.
	defer os.RemoveAll(runDir)
	run.Spec.ScratchDir = filepath.Join(runDir, "scratch")
	if err := os.Mkdir(run.Spec.ScratchDir, 0o700); err != nil {
		return run, fmt.Errorf("create scratch folder: %w", err)
	}

	if err := opts.Adapter.Prepare(run.Spec); err != nil {
		return run, fmt.Errorf("prepare: %w", err)
	}
	cmd, err := opts.Adapter.Command(run.Spec)
	if err != nil {
		return run, fmt.Errorf("build command: %w", err)
	}
	out, err := proc.Run(ctx, cmd, proc.Options{
		Timeout:    opts.Timeout,
		StdoutPath: filepath.Join(runDir, "stdout"),
		StderrPath: filepath.Join(runDir, "stderr"),
		MaxOutput:  proc.MaxOutput,
	})
	if err != nil {
		return run, err
	}
	run.TimedOut = out.TimedOut
	run.Duration = out.Duration
	if run.Result, err = opts.Adapter.Parse(run.Spec, out); err != nil {
		return run, fmt.Errorf("read results: %w", err)
	}
	restorePaths(&run)

	if opts.SaveLog != nil && run.Failed() {
		run.Log, err = opts.SaveLog(run.Spec, func(w io.Writer) error {
			return opts.Adapter.WriteLog(w, run.Spec, out)
		})
		if err != nil {
			// The results are still good, so only mention it.
			run.Log = ""
			run.Result.Notes = append(run.Result.Notes, fmt.Sprintf("some logs could not be saved: %v", err))
		}
	}
	return run, nil
}

// restorePaths makes the texts in the results point to the user's own files and
// not to the copy, which is about to be deleted. It also keeps two workers from
// reporting the same failure with different paths.
func restorePaths(run *adapter.Run) {
	restore := func(text *string) {
		*text = strings.ReplaceAll(*text, run.Spec.Workspace, run.Spec.ProjectDir)
	}
	restore(&run.Result.BrokenOutput)
	for i := range run.Result.Tests {
		restore(&run.Result.Tests[i].Message)
		restore(&run.Result.Tests[i].Output)
	}
}
