package report

import (
	"bytes"
	"strings"
	"testing"

	"github.com/AviK0928/seedflake/internal/adapter"
	"github.com/AviK0928/seedflake/internal/analyze"
)

func TestTable(t *testing.T) {
	summary := analyze.Summary{
		Runs:   20,
		Broken: []analyze.BrokenRun{{Index: 6, Seed: 106, Reason: "build failed: shop"}},
		Notes:  []string{"order was not shuffled"},
		Tests: []analyze.Test{
			{ID: adapter.TestID{Suite: "shop", Name: "TestCart"}, Verdict: analyze.Flaky,
				Passed: 14, Failed: 5, FailingSeeds: []int64{103, 107}, Message: "cart is empty"},
			{ID: adapter.TestID{Suite: "shop"}, Verdict: analyze.Failing,
				Failed: 19, FailingSeeds: []int64{100}, Message: "no\tdatabase"},
			{ID: adapter.TestID{Suite: "shop", Name: "TestPrice"}, Verdict: analyze.Stable, Passed: 19},
			{ID: adapter.TestID{Suite: "users"}, Verdict: analyze.Stable, Passed: 19},
		},
	}
	want := `RESULT   FAILED   SEED        TEST
flaky    5/19     103         shop TestCart
                                cart is empty
failing  19/19    100         shop (outside any test)
                                no database

20 runs: 1 flaky, 1 failing, 1 stable, 0 skipped
Run 7 (seed 106) broke and was not counted: build failed: shop
Note: order was not shuffled

SEED is the first seed that failed. To repeat that order, run the same command
with --seed SEED --runs 1.
`
	var got bytes.Buffer
	Table(&got, summary)
	if got.String() != want {
		t.Errorf("got:\n%s\nwant:\n%s", got.String(), want)
	}
}

func TestTableWithNothingToShow(t *testing.T) {
	var got bytes.Buffer
	Table(&got, analyze.Summary{Runs: 1})
	if want := "1 run: 0 flaky, 0 failing, 0 stable, 0 skipped\n"; got.String() != want {
		t.Errorf("got %q, want %q", got.String(), want)
	}
}

func TestBrokenShowsTheEndOfTheOutput(t *testing.T) {
	output := "first line\n" + strings.Repeat("middle\n", maxBrokenLines-1) + "last line\n"
	var got bytes.Buffer
	Broken(&got, adapter.RunResult{Broken: true, BrokenReason: "build failed: shop", BrokenOutput: output})

	for _, want := range []string{"build failed: shop", "(1 earlier line not shown)", "last line"} {
		if !strings.Contains(got.String(), want) {
			t.Errorf("output does not contain %q:\n%s", want, got.String())
		}
	}
	if strings.Contains(got.String(), "first line") {
		t.Error("output contains the first line, which should have been cut")
	}
}

func TestShorten(t *testing.T) {
	long := strings.Repeat("é", maxMessageLength+1)
	if got := []rune(shorten(long)); len(got) != maxMessageLength {
		t.Errorf("length = %d, want %d", len(got), maxMessageLength)
	}
}
