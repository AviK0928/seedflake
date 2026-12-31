package analyze

import (
	"fmt"
	"slices"
	"testing"

	"github.com/AviK0928/seedflake/internal/adapter"
)

// runsOf builds one run per letter for a single test: p passed, f failed,
// s skipped, - no result, b broken run. Seeds start at 100.
func runsOf(letters string) []adapter.Run {
	var runs []adapter.Run
	for i, letter := range letters {
		run := adapter.Run{Spec: adapter.RunSpec{Index: i, Seed: 100 + int64(i)}, Log: fmt.Sprintf("log%d", i)}
		result := adapter.TestResult{ID: adapter.TestID{Suite: "s", Name: "T"}}
		switch letter {
		case 'p':
			result.Status = adapter.StatusPassed
		case 'f':
			result.Status = adapter.StatusFailed
			result.Message = "reason " + string(rune('a'+i))
			result.Output = "output " + string(rune('a'+i))
		case 's':
			result.Status = adapter.StatusSkipped
		case 'b':
			run.Result = adapter.RunResult{Broken: true, BrokenReason: "no build"}
		}
		if result.Status != "" {
			run.Result.Tests = []adapter.TestResult{result}
		}
		runs = append(runs, run)
	}
	return runs
}

func TestAnalyzeVerdicts(t *testing.T) {
	tests := []struct {
		name       string
		runs       string
		want       Verdict
		wantPassed int
		wantFailed int
		wantSeeds  []int64
		wantOutput string // of the first failure
	}{
		{"always passes", "ppp", Stable, 3, 0, nil, ""},
		{"always fails", "fff", Failing, 0, 3, []int64{100, 101, 102}, "output a"},
		{"fails once", "ppfp", Flaky, 3, 1, []int64{102}, "output c"},
		{"passes once", "ffpf", Flaky, 1, 3, []int64{100, 101, 103}, "output a"},
		{"always skipped", "sss", Skipped, 0, 0, nil, ""},
		{"skips do not count as passes", "sfs", Failing, 0, 1, []int64{101}, "output b"},
		{"skips do not count as failures", "sps", Stable, 1, 0, nil, ""},
		{"missing results do not count", "p-p", Stable, 2, 0, nil, ""},
		{"broken runs do not count as failures", "pbp", Stable, 2, 0, nil, ""},
		{"one run", "f", Failing, 0, 1, []int64{100}, "output a"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			summary := Analyze(runsOf(tt.runs))
			if len(summary.Tests) != 1 {
				t.Fatalf("got %d tests, want 1", len(summary.Tests))
			}
			got := summary.Tests[0]
			if got.Verdict != tt.want || got.Passed != tt.wantPassed || got.Failed != tt.wantFailed {
				t.Errorf("got %s, %d passed, %d failed; want %s, %d, %d",
					got.Verdict, got.Passed, got.Failed, tt.want, tt.wantPassed, tt.wantFailed)
			}
			var seeds []int64
			for _, run := range got.FailedRuns {
				seeds = append(seeds, run.Seed)
			}
			if !slices.Equal(seeds, tt.wantSeeds) {
				t.Errorf("failed with seeds %v, want %v", seeds, tt.wantSeeds)
			}
			if len(got.Messages) != got.Failed {
				t.Errorf("got %d messages, want %d", len(got.Messages), got.Failed)
			}
			if got.FirstOutput != tt.wantOutput {
				t.Errorf("FirstOutput = %q, want %q", got.FirstOutput, tt.wantOutput)
			}
		})
	}
}

func TestAnalyzeBrokenRuns(t *testing.T) {
	got := Analyze(runsOf("pbp"))

	if got.Runs != 3 || got.UsableRuns() != 2 {
		t.Errorf("Runs = %d, UsableRuns = %d, want 3, 2", got.Runs, got.UsableRuns())
	}
	want := []ProblemRun{{RunRef{Index: 1, Seed: 101, Log: "log1"}, "no build"}}
	if !slices.Equal(got.Broken, want) {
		t.Errorf("Broken = %v, want %v", got.Broken, want)
	}
}

func TestAnalyzeTimedOutRunsStillCount(t *testing.T) {
	runs := runsOf("pf")
	runs[1].TimedOut = true

	got := Analyze(runs)
	want := []ProblemRun{{RunRef{Index: 1, Seed: 101, Log: "log1"}, "stopped at the time limit"}}
	if !slices.Equal(got.TimedOut, want) {
		t.Errorf("TimedOut = %v, want %v", got.TimedOut, want)
	}
	if flaky := got.With(Flaky); len(flaky) != 1 {
		t.Errorf("found %d flaky tests, want 1", len(flaky))
	}
}

func TestCounterFlaky(t *testing.T) {
	var c Counter
	var got []int
	for _, run := range runsOf("ppbfp") {
		c.Add(run)
		got = append(got, c.Flaky())
	}
	if want := []int{0, 0, 0, 1, 1}; !slices.Equal(got, want) {
		t.Errorf("flaky tests after each run = %v, want %v", got, want)
	}
}

func TestSummaryWithLeavesOutCodeOutsideTests(t *testing.T) {
	outside := func(letters string) []adapter.Run {
		runs := runsOf(letters)
		for i := range runs {
			runs[i].Result.Tests[0].ID.Name = ""
		}
		return runs
	}
	if got := Analyze(outside("pp")).With(Stable); len(got) != 0 {
		t.Errorf("counted %d stable tests, want 0", len(got))
	}
	if got := Analyze(outside("pf")).With(Flaky); len(got) != 1 {
		t.Errorf("found %d flaky entries, want 1", len(got))
	}
}

func TestAnalyzeListsEachNoteOnce(t *testing.T) {
	runs := runsOf("pp")
	runs[0].Result.Notes = []string{"a"}
	runs[1].Result.Notes = []string{"a", "b"}

	if got := Analyze(runs).Notes; !slices.Equal(got, []string{"a", "b"}) {
		t.Errorf("Notes = %v, want [a b]", got)
	}
}

func TestAnalyzeOrder(t *testing.T) {
	// Each string holds one test's results, one letter per run.
	results := map[string]string{
		"stable":      "pppp",
		"skipped":     "ssss",
		"failing":     "ffff",
		"flaky often": "fffp",
		"flaky b":     "fppp",
		"flaky a":     "pppf",
	}
	runs := make([]adapter.Run, 4)
	for name, letters := range results {
		for i, run := range runsOf(letters) {
			result := run.Result.Tests[0]
			result.ID.Name = name
			runs[i].Result.Tests = append(runs[i].Result.Tests, result)
		}
	}

	var got []string
	for _, test := range Analyze(runs).Tests {
		got = append(got, test.ID.Name)
	}
	want := []string{"flaky often", "flaky a", "flaky b", "failing", "stable", "skipped"}
	if !slices.Equal(got, want) {
		t.Errorf("order = %q\nwant    %q", got, want)
	}
}
