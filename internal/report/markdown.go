package report

import (
	"fmt"
	"html"
	"io"
	"strings"
	"time"

	"github.com/AviK0928/seedflake/internal/analyze"
)

const (
	// GitHub refuses a job summary of more than 1 MB, so limit what we list.
	markdownTests    = 50
	markdownMessages = 5
	markdownLines    = 40
	markdownBytes    = 4000 // of output shown for one test
)

// Markdown writes the report as GitHub Markdown, for example for the summary
// page of a GitHub Actions job.
func Markdown(w io.Writer, r Report) error {
	var b strings.Builder
	fmt.Fprintf(&b, "## seedflake: %s\n\n", r.headline())
	if r.Interrupted {
		fmt.Fprintf(&b, "**Interrupted** after %d of %s.\n\n", r.Summary.Runs, plural(r.Runs, "run"))
	}
	if r.neverWorked() {
		markdownNeverWorked(&b, r)
	} else {
		markdownResults(&b, r)
	}
	markdownSettings(&b, r)
	_, err := io.WriteString(w, b.String())
	return err
}

func markdownResults(b *strings.Builder, r Report) {
	s := r.Summary
	flaky, failing := s.With(analyze.Flaky), s.With(analyze.Failing)
	fmt.Fprintf(b, "| Flaky | Failing every time | Stable | Skipped |\n|---|---|---|---|\n| %d | %d | %d | %d |\n\n",
		len(flaky), len(failing), len(s.With(analyze.Stable)), len(s.With(analyze.Skipped)))

	if len(flaky) > 0 {
		b.WriteString("### Flaky tests\n\n| Test | Failure rate | 95% interval | Failed | First failing seed |\n|---|---|---|---|---|\n")
		for _, t := range limited(flaky) {
			fmt.Fprintf(b, "| %s | %s | %s | %d of %d | %d |\n", code(name(t)), percent(t.FailureRate()),
				interval(t.Interval()), t.Failed, t.Ran(), t.FailedRuns[0].Seed)
		}
		b.WriteString("\n")
		for _, t := range limited(flaky) {
			markdownTest(b, r, t)
		}
		markdownMore(b, len(flaky))
	}
	if command := r.confirmCommand(); command != "" {
		fmt.Fprintf(b, "%d runs shared one machine at a time. Tests that use the same port, database or file outside "+
			"the project can fail only because of that. To confirm, run one at a time:\n\n%s", r.Workers, block("sh", command))
	}
	if len(failing) > 0 {
		b.WriteString("### Failing every time\n\n")
		for _, t := range limited(failing) {
			markdownTest(b, r, t)
		}
		markdownMore(b, len(failing))
	}
	markdownRuns(b, "Broken runs", "These produced no usable results and are not counted.", s.Broken)
	markdownRuns(b, "Runs stopped at the time limit", "Their results are counted as far as they got.", s.TimedOut)

	if notes := r.stableNotes(); len(notes) > 0 {
		fmt.Fprintf(b, "### Stable tests\n\n%s\n\n", escape(strings.Join(notes, " ")))
	}
	for _, note := range s.Notes {
		fmt.Fprintf(b, "**Note:** %s\n\n", escape(note))
	}
}

// markdownTest writes the details of one test, folded away until clicked.
func markdownTest(b *strings.Builder, r Report, t analyze.Test) {
	fmt.Fprintf(b, "<details>\n<summary>%s</summary>\n\n", code(name(t)))
	b.WriteString("| Failures | Message |\n|---|---|\n")
	for i, m := range t.Messages {
		if i == markdownMessages {
			fmt.Fprintf(b, "| | and %s |\n", plural(len(t.Messages)-i, "other message"))
			break
		}
		fmt.Fprintf(b, "| %d | %s |\n", m.Count, code(shorten(m.Text())))
	}
	b.WriteString("\n")
	first := t.FailedRuns[0].Index + 1
	if t.Verdict == analyze.Flaky {
		fmt.Fprintf(b, "Repeat run %d, the first one that failed:\n\n%s", first, block("sh", r.repeatCommand(t)))
	}
	if output := cutBytes(t.FirstOutput, markdownBytes); strings.TrimSpace(output) != "" {
		output, _ = firstLines(output, markdownLines)
		fmt.Fprintf(b, "Output of the test in run %d:\n\n%s", first, block("text", output))
	}
	b.WriteString("</details>\n\n")
}

func markdownRuns(b *strings.Builder, title, explanation string, runs []analyze.ProblemRun) {
	if len(runs) == 0 {
		return
	}
	fmt.Fprintf(b, "### %s\n\n%s\n\n| Run | Seed | Reason |\n|---|---|---|\n", title, explanation)
	for i, run := range runs {
		if i == markdownTests {
			fmt.Fprintf(b, "| | | and %d more |\n", len(runs)-i)
			break
		}
		fmt.Fprintf(b, "| %d | %d | %s |\n", run.Index+1, run.Seed, escape(shorten(run.Reason)))
	}
	b.WriteString("\n")
}

func markdownNeverWorked(b *strings.Builder, r Report) {
	fmt.Fprintf(b, "Nothing was repeated. The reason: %s\n\n", escape(r.Summary.Broken[0].Reason))
	if output, more := firstLines(cutBytes(r.BrokenOutput, 10*markdownBytes), markdownLines); output != "" {
		b.WriteString(block("text", output))
		if more > 0 {
			b.WriteString("The log has the rest.\n\n")
		}
	}
	fmt.Fprintf(b, "%s\n\n", escape(strings.Join(copyHint, " ")))
}

func markdownSettings(b *strings.Builder, r Report) {
	target := r.Target
	if target == "" {
		target = "whole suite"
	}
	b.WriteString("<details>\n<summary>Settings</summary>\n\n| | |\n|---|---|\n")
	for _, row := range [][2]string{
		{"Project", r.Project},
		{"Language", r.Language},
		{"Target", target},
		{"Runs", fmt.Sprintf("%d finished of %d", r.Summary.Runs, r.Runs)},
		{"Workers", fmt.Sprint(r.Workers)},
		{"Base seed", fmt.Sprint(r.Seed)},
		{"Time limit per run", r.Timeout.String()},
		{"Time taken", r.Duration.Round(time.Second).String()},
		{"seedflake", r.Version},
	} {
		fmt.Fprintf(b, "| %s | %s |\n", row[0], code(row[1]))
	}
	b.WriteString("\n</details>\n")
}

func limited(tests []analyze.Test) []analyze.Test {
	return tests[:min(len(tests), markdownTests)]
}

func markdownMore(b *strings.Builder, total int) {
	if total > markdownTests {
		fmt.Fprintf(b, "And %d more, listed in report.json.\n\n", total-markdownTests)
	}
}

// escape makes text safe to put in Markdown, also in a table, by writing the
// special characters as HTML entities. Test names and messages can contain
// anything.
func escape(text string) string {
	return markdownSpecial.Replace(html.EscapeString(strings.Join(strings.Fields(text), " ")))
}

var markdownSpecial = strings.NewReplacer(
	"|", "&#124;", "`", "&#96;", "*", "&#42;", "_", "&#95;",
	"[", "&#91;", "]", "&#93;", "~", "&#126;", `\`, "&#92;",
)

// code formats a short text as code.
func code(text string) string {
	return "<code>" + escape(text) + "</code>"
}

// block formats text as a code block. The fence is longer than any run of
// backticks in the text, so the text cannot end the block early.
func block(language, text string) string {
	fence := "```"
	for strings.Contains(text, fence) {
		fence += "`"
	}
	return fmt.Sprintf("%s%s\n%s\n%s\n\n", fence, language, strings.Trim(text, "\n"), fence)
}

// cutBytes returns the start of text, without cutting a character in half.
func cutBytes(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	return strings.ToValidUTF8(text[:limit], "") + "\n..."
}
