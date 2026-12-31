// Package report shows results to the user.
package report

import (
	"fmt"
	"io"
	"strings"
	"unicode"

	"github.com/AviK0928/seedflake/internal/adapter"
	"github.com/AviK0928/seedflake/internal/analyze"
)

const (
	maxMessageLength = 100 // characters of a failure message shown in the table
	maxBrokenLines   = 40  // lines of output shown for a broken run
)

// Table writes the tests that need attention, flaky ones first, and then the
// totals. Stable and skipped tests are only counted.
func Table(w io.Writer, s analyze.Summary) {
	attention := s.Count(analyze.Flaky) + s.Count(analyze.Failing)
	if attention > 0 {
		fmt.Fprintf(w, "%-8s %-8s %-11s %s\n", "RESULT", "FAILED", "SEED", "TEST")
	}
	stable, skipped := 0, 0
	for _, t := range s.Tests {
		switch t.Verdict {
		case analyze.Flaky, analyze.Failing:
			failed := fmt.Sprintf("%d/%d", t.Failed, t.Ran())
			fmt.Fprintf(w, "%-8s %-8s %-11d %s\n", t.Verdict, failed, t.FailingSeeds[0], testName(t.ID))
			fmt.Fprintf(w, "%-8s %-8s %-11s   %s\n", "", "", "", shorten(t.Message))
		case analyze.Stable:
			if t.ID.Name != "" { // code outside any test is not a test
				stable++
			}
		case analyze.Skipped:
			skipped++
		}
	}
	if attention > 0 {
		fmt.Fprintln(w)
	}

	fmt.Fprintf(w, "%s: %d flaky, %d failing, %d stable, %d skipped\n",
		plural(s.Runs, "run"), s.Count(analyze.Flaky), s.Count(analyze.Failing), stable, skipped)
	for _, b := range s.Broken {
		fmt.Fprintf(w, "Run %d (seed %d) broke and was not counted: %s\n", b.Index+1, b.Seed, b.Reason)
	}
	for _, note := range s.Notes {
		fmt.Fprintf(w, "Note: %s\n", note)
	}
	if attention > 0 {
		fmt.Fprintln(w, "\nSEED is the first seed that failed. To repeat that order, run the same command")
		fmt.Fprintln(w, "with --seed SEED --runs 1.")
	}
}

// Broken explains why the first run was unusable, ending with the last part of
// its output.
func Broken(w io.Writer, result adapter.RunResult) {
	fmt.Fprintf(w, "The first run did not work, so nothing was repeated.\n%s\n", result.BrokenReason)
	output := strings.TrimSpace(result.BrokenOutput)
	if output == "" {
		return
	}
	lines := strings.Split(output, "\n")
	fmt.Fprintln(w)
	if extra := len(lines) - maxBrokenLines; extra > 0 {
		fmt.Fprintf(w, "(%s not shown)\n", plural(extra, "earlier line"))
		lines = lines[extra:]
	}
	fmt.Fprintln(w, strings.Join(lines, "\n"))
}

func testName(id adapter.TestID) string {
	if id.Name == "" {
		return id.Suite + " (outside any test)"
	}
	return id.Suite + " " + id.Name
}

// shorten makes a message fit on one line of the table.
func shorten(message string) string {
	runes := []rune(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, message))
	if len(runes) > maxMessageLength {
		return string(runes[:maxMessageLength-3]) + "..."
	}
	return string(runes)
}

func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}
