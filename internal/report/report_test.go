package report

import (
	"fmt"
	"testing"
	"time"

	"github.com/AviK0928/seedflake/internal/adapter"
	"github.com/AviK0928/seedflake/internal/analyze"
)

// sampleReport is the report of 20 runs with one of everything in them:
//
//	TestCart    fails in every fourth run, each time with another number
//	TestLogin   always fails
//	TestPrice   always passes
//	TestRare    always passes, but is missing from the run that timed out
//	TestSkip    is always skipped
//	run 7       is broken
//	run 9       is stopped at the time limit
func sampleReport() Report {
	var runs []adapter.Run
	for i := range 20 {
		run := adapter.Run{Spec: adapter.RunSpec{Index: i, Seed: 100 + int64(i)}}
		add := func(name string, status adapter.Status, message, output string) {
			run.Result.Tests = append(run.Result.Tests, adapter.TestResult{
				ID: adapter.TestID{Suite: "shop", Name: name}, Status: status, Message: message, Output: output,
			})
		}
		switch i {
		case 6:
			run.Result = adapter.RunResult{Broken: true, BrokenReason: "build failed: shop"}
		default:
			if i%4 == 3 {
				add("TestCart", adapter.StatusFailed, fmt.Sprintf("cart_test.go:9: took %dms", i), "output of TestCart\n")
			} else {
				add("TestCart", adapter.StatusPassed, "", "")
			}
			add("TestLogin", adapter.StatusFailed, "wrong password", "")
			add("TestPrice", adapter.StatusPassed, "", "")
			add("TestSkip", adapter.StatusSkipped, "", "")
			if i == 8 {
				run.TimedOut = true
			} else {
				add("TestRare", adapter.StatusPassed, "", "")
			}
		}
		if run.Failed() {
			run.Log = fmt.Sprintf("logs/run-%d.log", i+1)
		}
		runs = append(runs, run)
	}
	runs[0].Result.Notes = []string{"JUnit 4 tests were not shuffled"}

	return Report{
		Version:   "v1.2.3",
		Project:   "/home/me/shop",
		Language:  "go",
		Runs:      20,
		Workers:   2,
		Seed:      100,
		Timeout:   10 * time.Minute,
		StartedAt: time.Date(2026, 12, 31, 15, 4, 5, 0, time.UTC),
		Duration:  90 * time.Second,
		ExitCode:  1,
		Summary:   analyze.Analyze(runs),
		Folder:    ".seedflake",
		Command:   testCommand,
	}
}

func testCommand(workers, runs int, seed int64) string {
	return fmt.Sprintf("seedflake run --workers %d --runs %d --seed %d", workers, runs, seed)
}

// neverWorkedReport is the report of a first run that did not compile.
func neverWorkedReport() Report {
	r := sampleReport()
	r.ExitCode = 2
	r.BrokenOutput = "a.go:1: undefined: x\n"
	r.Summary = analyze.Analyze([]adapter.Run{{
		Spec:   adapter.RunSpec{Seed: 100},
		Result: adapter.RunResult{Broken: true, BrokenReason: "build failed: shop"},
		Log:    "logs/run-1.log",
	}})
	return r
}

func TestHeadline(t *testing.T) {
	report := func(runs int, verdicts ...analyze.Verdict) Report {
		r := Report{Summary: analyze.Summary{Runs: runs}}
		for _, v := range verdicts {
			r.Summary.Tests = append(r.Summary.Tests, analyze.Test{ID: adapter.TestID{Name: "T"}, Verdict: v})
		}
		return r
	}
	tests := []struct {
		report Report
		want   string
	}{
		{report(20, analyze.Flaky, analyze.Failing), "1 flaky test in 20 runs"},
		{report(20, analyze.Flaky, analyze.Flaky), "2 flaky tests in 20 runs"},
		{report(20, analyze.Failing), "no flaky tests in 20 runs, but 1 test fails every time"},
		{report(20, analyze.Failing, analyze.Failing), "no flaky tests in 20 runs, but 2 tests fail every time"},
		{report(1, analyze.Stable), "no flaky tests in 1 run"},
		{neverWorkedReport(), "the first run did not work"},
	}
	for _, tt := range tests {
		if got := tt.report.headline(); got != tt.want {
			t.Errorf("got %q, want %q", got, tt.want)
		}
	}
}

func TestPercent(t *testing.T) {
	for rate, want := range map[float64]string{
		0: "0%", 0.004: "0.4%", 0.05: "5%", 0.0888: "8.9%", 0.139108: "14%",
		0.25: "25%", 0.5: "50%", 0.95: "95%", 0.996: "99.6%", 1: "100%",
	} {
		if got := percent(rate); got != want {
			t.Errorf("percent(%g) = %s, want %s", rate, got, want)
		}
	}
}
