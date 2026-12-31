// Package report shows results to the user: on the terminal, as JSON for other
// programs, and as Markdown for a web page.
package report

import (
	"cmp"
	"fmt"
	"math"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/AviK0928/seedflake/internal/analyze"
)

// Report is everything that the three formats show.
type Report struct {
	Version string // seedflake's own version

	Project  string // the project's folder, as the user should see it
	Language string
	Target   string
	Runs     int // how many runs were asked for
	Workers  int
	Seed     int64 // the base seed
	Timeout  time.Duration

	StartedAt   time.Time
	Duration    time.Duration
	Interrupted bool
	ExitCode    int

	Summary analyze.Summary

	// BrokenOutput is the output of the first run if that run was broken, which
	// means that nothing was repeated.
	BrokenOutput string

	// Folder is the report folder, as the user should see it.
	Folder string

	// Command returns the command that repeats these runs with other settings.
	Command func(workers, runs int, seed int64) string
}

// neverWorked reports whether the first run was broken, so that there are no
// results at all.
func (r Report) neverWorked() bool {
	return r.Summary.UsableRuns() == 0
}

// headline sums the report up in one line.
func (r Report) headline() string {
	flaky, failing := len(r.Summary.With(analyze.Flaky)), len(r.Summary.With(analyze.Failing))
	runs := plural(r.Summary.Runs, "run")
	switch {
	case r.neverWorked():
		return "the first run did not work"
	case flaky > 0:
		return fmt.Sprintf("%s in %s", plural(flaky, "flaky test"), runs)
	case failing > 0:
		return fmt.Sprintf("no flaky tests in %s, but %s every time", runs, count(failing, "test fails", "tests fail"))
	default:
		return "no flaky tests in " + runs
	}
}

// repeatCommand returns the command that repeats the first run in which t
// failed.
func (r Report) repeatCommand(t analyze.Test) string {
	return r.Command(1, 1, t.FailedRuns[0].Seed)
}

// confirmCommand returns the command that does the same runs one at a time, or
// "" if there is nothing to confirm that way.
func (r Report) confirmCommand() string {
	if r.Workers == 1 || len(r.Summary.With(analyze.Flaky)) == 0 {
		return ""
	}
	return r.Command(1, r.Runs, r.Seed)
}

// logPath returns where the user finds a run's log, or "" if there is none.
func (r Report) logPath(run analyze.RunRef) string {
	if run.Log == "" {
		return ""
	}
	return filepath.Join(r.Folder, run.Log)
}

// stableNotes says what the clean results mean, one sentence per string. It
// returns nothing if no test was stable.
func (r Report) stableNotes() []string {
	stable := r.Summary.With(analyze.Stable)
	runs := r.Summary.UsableRuns()
	if len(stable) == 0 {
		return nil
	}
	notes := []string{
		fmt.Sprintf("%s every time.", count(len(stable), "test passed", "tests passed")),
		fmt.Sprintf("With %s, a test that fails more than %s of the time would have been caught with 95%% probability.",
			plural(runs, "run"), percent(analyze.DetectableRate(runs))),
		"This assumes that the runs do not affect each other.",
	}
	const rare = 0.01
	if needed := analyze.RunsNeeded(rare); runs < needed {
		notes = append(notes, fmt.Sprintf("To catch tests that fail %s of the time, use --runs %d.", percent(rare), needed))
	}
	fewer := 0
	for _, t := range stable {
		if t.Ran() < runs {
			fewer++
		}
	}
	if fewer > 0 {
		notes = append(notes, fmt.Sprintf("%d of these tests ran in fewer runs than that, so less is known about %s.",
			fewer, pick(fewer, "it", "them")))
	}
	return notes
}

// percent formats a rate. Rates close to 0% or 100% get a decimal, so that a
// test that fails 0.4% or 99.6% of the time does not seem to be stable or
// failing.
func percent(rate float64) string {
	p := rate * 100
	if p < 10 || p > 90 {
		p = math.Round(p*10) / 10
	} else {
		p = math.Round(p)
	}
	return fmt.Sprintf("%g%%", p)
}

// interval formats a range of rates.
func interval(i analyze.Interval) string {
	return percent(i.Low) + " to " + percent(i.High)
}

// name returns how a test is shown.
func name(t analyze.Test) string {
	return t.ID.Suite + " " + cmp.Or(t.ID.Name, "(no single test to blame)")
}

// shorten makes a message fit on one line.
func shorten(message string) string {
	const limit = 120
	runes := []rune(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, message))
	if len(runes) > limit {
		return string(runes[:limit-3]) + "..."
	}
	return string(runes)
}

// firstLines returns the first limit lines of text and how many it left out.
func firstLines(text string, limit int) (string, int) {
	lines := strings.Split(strings.Trim(text, "\n"), "\n")
	if len(lines) <= limit {
		return strings.Join(lines, "\n"), 0
	}
	return strings.Join(lines[:limit], "\n"), len(lines) - limit
}

func plural(n int, noun string) string {
	return count(n, noun, noun+"s")
}

func count(n int, one, many string) string {
	return fmt.Sprintf("%d %s", n, pick(n, one, many))
}

func pick(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
