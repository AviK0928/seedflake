package report

import (
	"bytes"
	"strings"
	"testing"

	"github.com/AviK0928/seedflake/internal/adapter"
	"github.com/AviK0928/seedflake/internal/analyze"
)

func terminal(r Report) string {
	var b bytes.Buffer
	Terminal(&b, r)
	return b.String()
}

func TestTerminal(t *testing.T) {
	want := `seedflake: 1 flaky test in 20 runs
1 flaky, 1 failing, 2 stable, 1 skipped

Flaky
  shop TestCart
    failed 5 of 19 runs: 26%, 95% interval 12% to 49%
      5x  cart_test.go:9: took <n>ms
    first failed in run 4, with seed 103
    log:    .seedflake/logs/run-4.log
    repeat: seedflake run --workers 1 --runs 1 --seed 103

Failing every time
  shop TestLogin
     19x  wrong password

Broken runs, not counted above
  run 7, seed 106: build failed: shop
    log: .seedflake/logs/run-7.log

Runs stopped at the time limit, counted as far as they got
  run 9, seed 108: stopped at the time limit
    log: .seedflake/logs/run-9.log

Stable
  2 tests passed every time.
  With 19 runs, a test that fails more than 15% of the time would have been caught with 95% probability.
  This assumes that the runs do not affect each other.
  To catch tests that fail 1% of the time, use --runs 299.
  1 of these tests ran in fewer runs than that, so less is known about it.

Note: JUnit 4 tests were not shuffled

2 runs shared this machine at a time. Tests that use the same port, database or
file outside the project can fail only because of that. To confirm, run one at a time:
  seedflake run --workers 1 --runs 20 --seed 100
`
	if got := terminal(sampleReport()); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestTerminalSuggestsOneWorker(t *testing.T) {
	const suggestion = "run one at a time"

	r := sampleReport()
	r.Workers = 1
	if strings.Contains(terminal(r), suggestion) {
		t.Error("suggests one worker when there was only one")
	}

	r = sampleReport()
	r.Summary.Tests = r.Summary.With(analyze.Failing)
	if strings.Contains(terminal(r), suggestion) {
		t.Error("suggests one worker when nothing is flaky")
	}
}

func TestTerminalWhenTheFirstRunIsBroken(t *testing.T) {
	r := neverWorkedReport()
	r.BrokenOutput = "first error\n" + strings.Repeat("another error\n", terminalLines+1)
	got := terminal(r)
	for _, want := range []string{
		"seedflake: the first run did not work\n",
		"The reason: build failed: shop\n",
		"\nfirst error\n",
		"(2 more lines in the log)\n",
		"log: .seedflake/logs/run-1.log\n",
		"temporary copy",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("output does not contain %q:\n%s", want, got)
		}
	}
}

func TestTerminalLimitsLongLists(t *testing.T) {
	r := sampleReport()
	cart := r.Summary.With(analyze.Flaky)[0]
	for _, message := range []string{"b", "c", "d", "e"} {
		cart.Messages = append(cart.Messages, analyze.MessageGroup{Example: message, Count: 1})
	}
	r.Summary.Tests = nil
	for range terminalTests + 3 {
		r.Summary.Tests = append(r.Summary.Tests, cart)
	}
	got := terminal(r)
	if n := strings.Count(got, "shop TestCart\n"); n != terminalTests {
		t.Errorf("listed %d tests, want %d", n, terminalTests)
	}
	for _, want := range []string{"and 3 more, listed in report.json", "and 2 other messages"} {
		if !strings.Contains(got, want) {
			t.Errorf("output does not contain %q", want)
		}
	}
}

func TestTerminalNamesCodeOutsideTests(t *testing.T) {
	r := sampleReport()
	r.Summary.Tests[0].ID = adapter.TestID{Suite: "shop"}
	if got := terminal(r); !strings.Contains(got, "shop (no single test to blame)\n") {
		t.Errorf("output does not name the code outside any test:\n%s", got)
	}
}

func TestShorten(t *testing.T) {
	if got := []rune(shorten(strings.Repeat("é", 200))); len(got) != 120 {
		t.Errorf("length = %d, want 120", len(got))
	}
	if got := shorten("a\tb\x1b[31m"); got != "a b [31m" {
		t.Errorf("got %q, want control characters replaced", got)
	}
}
