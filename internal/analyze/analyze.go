// Package analyze compares the runs of a suite, test by test. It is pure: it
// reads no files, no clock and no random numbers.
package analyze

import (
	"cmp"
	"slices"

	"github.com/AviK0928/seedflake/internal/adapter"
)

// Verdict says what all the runs together show about one test.
type Verdict string

// The verdicts, in the order they are reported.
const (
	// Flaky means the test passed at least once and failed at least once.
	Flaky Verdict = "flaky"
	// Failing means the test failed every time it ran.
	Failing Verdict = "failing"
	// Stable means the test passed every time it ran.
	Stable Verdict = "stable"
	// Skipped means the test was skipped every time, so it never ran.
	Skipped Verdict = "skipped"
)

// verdictOrder lists the verdicts in the order they are reported.
var verdictOrder = []Verdict{Flaky, Failing, Stable, Skipped}

// Test is what the runs show about one test.
type Test struct {
	ID      adapter.TestID
	Verdict Verdict

	// Passed and Failed count the runs with that result. Runs that skipped the
	// test, or ended before reaching it, are in neither.
	Passed int
	Failed int

	// FailingSeeds are the seeds of the runs where the test failed, in run
	// order. Message is the reason given in the first of those runs.
	FailingSeeds []int64
	Message      string
}

// Ran returns how many times the test ran.
func (t Test) Ran() int { return t.Passed + t.Failed }

// BrokenRun is a run that produced no usable results.
type BrokenRun struct {
	Index  int
	Seed   int64
	Reason string
}

// Summary is the result of comparing all the runs.
type Summary struct {
	// Runs counts every finished run, including the broken ones.
	Runs   int
	Broken []BrokenRun

	// Tests is sorted by verdict, then by how often the test failed, then by
	// name.
	Tests []Test

	// Notes are the adapter's messages, each listed once.
	Notes []string
}

// Count returns how many tests have the given verdict.
func (s Summary) Count(v Verdict) int {
	n := 0
	for _, t := range s.Tests {
		if t.Verdict == v {
			n++
		}
	}
	return n
}

// Analyze compares the runs and classifies every test in them.
func Analyze(runs []adapter.Run) Summary {
	summary := Summary{Runs: len(runs)}
	byID := map[adapter.TestID]*Test{}
	for _, run := range runs {
		for _, note := range run.Result.Notes {
			if !slices.Contains(summary.Notes, note) {
				summary.Notes = append(summary.Notes, note)
			}
		}
		if run.Result.Broken {
			summary.Broken = append(summary.Broken, BrokenRun{
				Index:  run.Spec.Index,
				Seed:   run.Spec.Seed,
				Reason: run.Result.BrokenReason,
			})
			continue
		}
		for _, result := range run.Result.Tests {
			t := byID[result.ID]
			if t == nil {
				t = &Test{ID: result.ID}
				byID[result.ID] = t
			}
			t.add(result, run.Spec.Seed)
		}
	}

	for _, t := range byID {
		t.Verdict = classify(t.Passed, t.Failed)
		summary.Tests = append(summary.Tests, *t)
	}
	slices.SortFunc(summary.Tests, compareTests)
	return summary
}

// add counts one result.
func (t *Test) add(result adapter.TestResult, seed int64) {
	switch result.Status {
	case adapter.StatusPassed:
		t.Passed++
	case adapter.StatusFailed:
		if t.Failed == 0 {
			t.Message = result.Message
		}
		t.Failed++
		t.FailingSeeds = append(t.FailingSeeds, seed)
	}
}

func classify(passed, failed int) Verdict {
	switch {
	case passed > 0 && failed > 0:
		return Flaky
	case failed > 0:
		return Failing
	case passed > 0:
		return Stable
	default:
		return Skipped
	}
}

func compareTests(a, b Test) int {
	return cmp.Or(
		cmp.Compare(slices.Index(verdictOrder, a.Verdict), slices.Index(verdictOrder, b.Verdict)),
		// Compares the failure rates a.Failed/a.Ran() and b.Failed/b.Ran(),
		// highest first, without dividing.
		cmp.Compare(b.Failed*a.Ran(), a.Failed*b.Ran()),
		cmp.Compare(a.ID.Suite, b.ID.Suite),
		cmp.Compare(a.ID.Name, b.ID.Name),
	)
}
