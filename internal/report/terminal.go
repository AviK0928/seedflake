package report

import (
	"fmt"
	"io"
	"strings"

	"github.com/AviK0928/seedflake/internal/analyze"
)

const (
	terminalTests    = 20 // tests listed in each section
	terminalMessages = 3  // failure messages listed for each test
	terminalLines    = 40 // lines of output shown when the first run is broken
)

// Terminal writes the report for a person at a terminal.
func Terminal(w io.Writer, r Report) {
	fmt.Fprintf(w, "seedflake: %s\n", r.headline())
	if r.neverWorked() {
		terminalNeverWorked(w, r)
		return
	}
	s := r.Summary
	flaky, failing := s.With(analyze.Flaky), s.With(analyze.Failing)
	fmt.Fprintf(w, "%d flaky, %d failing, %d stable, %d skipped\n",
		len(flaky), len(failing), len(s.With(analyze.Stable)), len(s.With(analyze.Skipped)))

	section(w, "Flaky", flaky, func(t analyze.Test) {
		fmt.Fprintf(w, "  %s\n", name(t))
		fmt.Fprintf(w, "    failed %d of %d runs: %s, 95%% interval %s\n",
			t.Failed, t.Ran(), percent(t.FailureRate()), interval(t.Interval()))
		terminalMessagesOf(w, t)
		first := t.FailedRuns[0]
		fmt.Fprintf(w, "    first failed in run %d, with seed %d\n", first.Index+1, first.Seed)
		if log := r.logPath(first); log != "" {
			fmt.Fprintf(w, "    log:    %s\n", log)
		}
		fmt.Fprintf(w, "    repeat: %s\n", r.repeatCommand(t))
	})
	section(w, "Failing every time", failing, func(t analyze.Test) {
		fmt.Fprintf(w, "  %s\n", name(t))
		terminalMessagesOf(w, t)
	})
	problems(w, r, "Broken runs, not counted above", s.Broken)
	problems(w, r, "Runs stopped at the time limit, counted as far as they got", s.TimedOut)

	if notes := r.stableNotes(); len(notes) > 0 {
		fmt.Fprintln(w, "\nStable")
		for _, note := range notes {
			fmt.Fprintf(w, "  %s\n", note)
		}
	}
	for _, note := range s.Notes {
		fmt.Fprintf(w, "\nNote: %s\n", note)
	}
	if command := r.confirmCommand(); command != "" {
		fmt.Fprintf(w, "\n%d runs shared this machine at a time. Tests that use the same port, database or\n", r.Workers)
		fmt.Fprintln(w, "file outside the project can fail only because of that. To confirm, run one at a time:")
		fmt.Fprintf(w, "  %s\n", command)
	}
}

// section writes a titled list of tests, or nothing if there are none.
func section(w io.Writer, title string, tests []analyze.Test, write func(analyze.Test)) {
	if len(tests) == 0 {
		return
	}
	fmt.Fprintf(w, "\n%s\n", title)
	for i, t := range tests {
		if i == terminalTests {
			fmt.Fprintf(w, "\n  and %d more, listed in report.json\n", len(tests)-i)
			return
		}
		if i > 0 {
			fmt.Fprintln(w)
		}
		write(t)
	}
}

func terminalMessagesOf(w io.Writer, t analyze.Test) {
	for i, group := range t.Messages {
		if i == terminalMessages {
			fmt.Fprintf(w, "    and %s\n", plural(len(t.Messages)-i, "other message"))
			return
		}
		fmt.Fprintf(w, "    %4s  %s\n", fmt.Sprintf("%dx", group.Count), shorten(group.Text()))
	}
}

func problems(w io.Writer, r Report, title string, runs []analyze.ProblemRun) {
	if len(runs) == 0 {
		return
	}
	fmt.Fprintf(w, "\n%s\n", title)
	for _, run := range runs {
		fmt.Fprintf(w, "  run %d, seed %d: %s\n", run.Index+1, run.Seed, shorten(run.Reason))
		if log := r.logPath(run.RunRef); log != "" {
			fmt.Fprintf(w, "    log: %s\n", log)
		}
	}
}

// terminalNeverWorked explains why the first run was unusable.
func terminalNeverWorked(w io.Writer, r Report) {
	run := r.Summary.Broken[0]
	fmt.Fprintf(w, "Nothing was repeated. The reason: %s\n", run.Reason)
	// The first errors usually cause the later ones, so show the beginning.
	if output, more := firstLines(r.BrokenOutput, terminalLines); output != "" {
		fmt.Fprintf(w, "\n%s\n", output)
		if more > 0 {
			fmt.Fprintf(w, "(%s in the log)\n", plural(more, "more line"))
		}
	}
	if log := r.logPath(run.RunRef); log != "" {
		fmt.Fprintf(w, "\nlog: %s\n", log)
	}
	fmt.Fprintf(w, "\n%s\n", strings.Join(copyHint, "\n"))
}

// copyHint is shown when the first run was broken.
var copyHint = []string{
	"The tests ran in a temporary copy of the project, without .git, virtual",
	"environments, caches and build output. If they work when you run them yourself,",
	"they may need one of those, or a file outside the project folder, such as ../lib.",
	"If a parent folder is the real root of the project, run seedflake there instead.",
}
