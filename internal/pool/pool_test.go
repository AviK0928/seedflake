package pool

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/AviK0928/seedflake/internal/adapter"
)

// fake is an adapter whose command does nothing. A run is broken when its index
// is in brokenRuns.
type fake struct {
	brokenRuns []int
}

func (fake) Name() string                  { return "fake" }
func (fake) Detect(string) bool            { return true }
func (fake) Prepare(adapter.RunSpec) error { return nil }

func (fake) Command(run adapter.RunSpec) (adapter.Command, error) {
	return adapter.Command{Path: "true", Dir: run.Workspace}, nil
}

func (f fake) Parse(run adapter.RunSpec, _ adapter.ProcResult) (adapter.RunResult, error) {
	return adapter.RunResult{Broken: slices.Contains(f.brokenRuns, run.Index)}, nil
}

func TestRunSeeds(t *testing.T) {
	tests := []struct {
		name       string
		brokenRuns []int
		wantSeeds  []int64
	}{
		{"all runs", nil, []int64{10, 11, 12}},
		{"stops when the first run is broken", []int{0}, []int64{10}},
		{"continues when a later run is broken", []int{1}, []int64{10, 11, 12}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reported := 0
			runs, err := Run(context.Background(), Options{
				Adapter:    fake{tt.brokenRuns},
				ProjectDir: t.TempDir(),
				Runs:       3,
				Seed:       10,
				OnRun:      func(adapter.Run) { reported++ },
			})
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
			var seeds []int64
			for _, run := range runs {
				seeds = append(seeds, run.Spec.Seed)
			}
			if !slices.Equal(seeds, tt.wantSeeds) {
				t.Errorf("seeds = %v, want %v", seeds, tt.wantSeeds)
			}
			if reported != len(runs) {
				t.Errorf("OnRun was called %d times, want %d", reported, len(runs))
			}
		})
	}
}

func TestRunKeepsFinishedRunsWhenCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	runs, err := Run(ctx, Options{
		Adapter:    fake{},
		ProjectDir: t.TempDir(),
		Runs:       5,
		OnRun: func(run adapter.Run) {
			if run.Spec.Index == 1 {
				cancel()
			}
		},
	})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want context.Canceled", err)
	}
	if len(runs) != 2 {
		t.Errorf("got %d runs, want 2", len(runs))
	}
}
