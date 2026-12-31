package report

import (
	"fmt"
	"io"
	"os"
	"time"

	"github.com/AviK0928/seedflake/internal/adapter"
	"github.com/AviK0928/seedflake/internal/analyze"
)

// Progress shows how far the runs have got. On a terminal it keeps rewriting one
// line. Anywhere else, such as a CI log, it writes one line per run.
type Progress struct {
	w       io.Writer
	live    bool // rewrite one line
	total   int
	workers int

	counter analyze.Counter
	done    int
	spent   time.Duration // the durations of the finished runs, added up
}

// NewProgress starts showing the progress of total runs, done by the given
// number of workers.
func NewProgress(w io.Writer, total, workers int) *Progress {
	return newProgress(w, isTerminal(w), total, workers)
}

func newProgress(w io.Writer, live bool, total, workers int) *Progress {
	p := &Progress{w: w, live: live, total: total, workers: workers}
	if live {
		p.rewrite(fmt.Sprintf("0/%d runs", total))
	}
	return p
}

// Add shows that a run has finished.
func (p *Progress) Add(run adapter.Run) {
	p.done++
	p.spent += run.Duration
	p.counter.Add(run)

	status := fmt.Sprintf("%d flaky so far", p.counter.Flaky())
	if left := p.timeLeft(); left > 0 {
		status += fmt.Sprintf(", about %s left", left)
	}
	if p.live {
		p.rewrite(fmt.Sprintf("%d/%d runs, %s", p.done, p.total, status))
		return
	}
	fmt.Fprintf(p.w, "%d/%d runs, %s (seed %d: %s)\n", p.done, p.total, status, run.Spec.Seed, outcome(run))
}

// Finish removes the live line, so that the report starts on a clean one.
func (p *Progress) Finish() {
	if p.live {
		p.rewrite("")
	}
}

// rewrite replaces the current line of the terminal.
func (p *Progress) rewrite(line string) {
	// \r goes to the start of the line, and \x1b[K clears the rest of it.
	fmt.Fprintf(p.w, "\r%s\x1b[K", line)
}

// timeLeft estimates how long the remaining runs will take, assuming that they
// are like the finished ones and that every worker stays busy.
func (p *Progress) timeLeft() time.Duration {
	remaining := p.total - p.done
	if remaining == 0 {
		return 0
	}
	average := p.spent / time.Duration(p.done)
	left := average * time.Duration(remaining) / time.Duration(p.workers)
	return max(left.Round(time.Second), time.Second)
}

// outcome describes one run in a few words.
func outcome(run adapter.Run) string {
	failed := 0
	for _, t := range run.Result.Tests {
		if t.Status == adapter.StatusFailed {
			failed++
		}
	}
	switch {
	case run.Result.Broken:
		return "broken"
	case run.TimedOut:
		return fmt.Sprintf("timed out, %d failed", failed)
	case failed > 0:
		return fmt.Sprintf("%d failed", failed)
	default:
		return "all passed"
	}
}

// isTerminal reports whether w is a terminal that can rewrite a line. A terminal
// is a character device. So is /dev/null, where it makes no difference.
func isTerminal(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok || os.Getenv("TERM") == "dumb" {
		return false
	}
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}
