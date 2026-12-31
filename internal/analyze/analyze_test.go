package analyze

import (
	"slices"
	"testing"

	"github.com/AviK0928/seedflake/internal/adapter"
)

// runsOf builds one run per letter for a single test: p passed, f failed,
// s skipped, - no result, b broken run. Seeds start at 100.
func runsOf(letters string) []adapter.Run {
	var runs []adapter.Run
	for i, letter := range letters {
		run := adapter.Run{Spec: adapter.RunSpec{Index: i, Seed: 100 + int64(i)}}
		result := adapter.TestResult{ID: adapter.TestID{Suite: "s", Name: "T"}}
		switch letter {
		case 'p':
			result.Status = adapter.StatusPassed
		case 'f':
			result.Status = adapter.StatusFailed
			result.Message = "reason " + string(rune('0'+i))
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
		name        string
		runs        string
		want        Verdict
		wantPassed  int
		wantFailed  int
		wantSeeds   []int64
		wantMessage string
	}{
		{"always passes", "ppp", Stable, 3, 0, nil, ""},
		{"always fails", "fff", Failing, 0, 3, []int64{100, 101, 102}, "reason 0"},
		{"fails once", "ppfp", Flaky, 3, 1, []int64{102}, "reason 2"},
		{"passes once", "ffpf", Flaky, 1, 3, []int64{100, 101, 103}, "reason 0"},
		{"always skipped", "sss", Skipped, 0, 0, nil, ""},
		{"skips do not count as passes", "sfs", Failing, 0, 1, []int64{101}, "reason 1"},
		{"skips do not count as failures", "sps", Stable, 1, 0, nil, ""},
		{"missing results do not count", "p-p", Stable, 2, 0, nil, ""},
		{"broken runs do not count as failures", "pbp", Stable, 2, 0, nil, ""},
		{"one run", "f", Failing, 0, 1, []int64{100}, "reason 0"},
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
			if !slices.Equal(got.FailingSeeds, tt.wantSeeds) {
				t.Errorf("FailingSeeds = %v, want %v", got.FailingSeeds, tt.wantSeeds)
			}
			if got.Message != tt.wantMessage {
				t.Errorf("Message = %q, want %q", got.Message, tt.wantMessage)
			}
		})
	}
}

func TestAnalyzeBrokenRuns(t *testing.T) {
	got := Analyze(runsOf("pbp"))

	if got.Runs != 3 {
		t.Errorf("Runs = %d, want 3", got.Runs)
	}
	want := []ProblemRun{{Index: 1, Seed: 101, Reason: "no build"}}
	if !slices.Equal(got.Broken, want) {
		t.Errorf("Broken = %v, want %v", got.Broken, want)
	}
}

func TestAnalyzeTimedOutRunsStillCount(t *testing.T) {
	runs := runsOf("pf")
	runs[1].TimedOut = true

	got := Analyze(runs)
	want := []ProblemRun{{Index: 1, Seed: 101, Reason: "timed out"}}
	if !slices.Equal(got.TimedOut, want) {
		t.Errorf("TimedOut = %v, want %v", got.TimedOut, want)
	}
	if got.Count(Flaky) != 1 {
		t.Errorf("found %d flaky tests, want 1", got.Count(Flaky))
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
