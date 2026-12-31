// Package pool decides which runs happen and when. For now it does them one
// after another, in the user's own project folder.
package pool

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/AviK0928/seedflake/internal/adapter"
	"github.com/AviK0928/seedflake/internal/proc"
)

// Options says what to run.
type Options struct {
	Adapter    adapter.Adapter
	ProjectDir string // absolute path
	Target     string
	Runs       int
	Seed       int64 // run i, counting from 0, uses Seed+i
	Timeout    time.Duration

	// OnRun is called after each run finishes. It may be nil.
	OnRun func(adapter.Run)
}

// Run runs the suite opts.Runs times and returns the finished runs in order.
//
// The first run is a check. If it is broken, Run stops there and returns only
// that run, because repeating a build that fails would waste the user's time.
//
// If ctx is cancelled or something goes wrong, Run returns the runs that did
// finish together with the error.
func Run(ctx context.Context, opts Options) ([]adapter.Run, error) {
	var runs []adapter.Run
	for i := range opts.Runs {
		run, err := runOnce(ctx, opts, i)
		if err != nil {
			return runs, fmt.Errorf("run %d of %d: %w", i+1, opts.Runs, err)
		}
		runs = append(runs, run)
		if opts.OnRun != nil {
			opts.OnRun(run)
		}
		if i == 0 && run.Result.Broken {
			break
		}
	}
	return runs, nil
}

// runOnce does run number index.
func runOnce(ctx context.Context, opts Options, index int) (adapter.Run, error) {
	scratch, err := os.MkdirTemp("", "seedflake-")
	if err != nil {
		return adapter.Run{}, fmt.Errorf("create scratch folder: %w", err)
	}
	defer os.RemoveAll(scratch)

	spec := adapter.RunSpec{
		Index:      index,
		Seed:       opts.Seed + int64(index),
		ProjectDir: opts.ProjectDir,
		Workspace:  opts.ProjectDir,
		ScratchDir: scratch,
		Target:     opts.Target,
		Timeout:    opts.Timeout,
	}
	if err := opts.Adapter.Prepare(spec); err != nil {
		return adapter.Run{}, fmt.Errorf("prepare: %w", err)
	}
	cmd, err := opts.Adapter.Command(spec)
	if err != nil {
		return adapter.Run{}, fmt.Errorf("build command: %w", err)
	}
	out, err := proc.Run(ctx, cmd, filepath.Join(scratch, "stdout"), filepath.Join(scratch, "stderr"))
	if err != nil {
		return adapter.Run{}, err
	}
	result, err := opts.Adapter.Parse(spec, out)
	if err != nil {
		return adapter.Run{}, fmt.Errorf("read results: %w", err)
	}
	return adapter.Run{Spec: spec, Result: result, Duration: out.Duration}, nil
}
