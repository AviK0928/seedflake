package report

import (
	"encoding/json"
	"io"
	"math"
	"time"

	"github.com/AviK0928/seedflake/internal/analyze"
)

// SchemaVersion is the version of the JSON structure. It goes up when a field is
// removed or changes its meaning. Adding a field does not change it.
//
// docs/report-json.md describes the structure for users. Keep the two the same.
const SchemaVersion = 1

type jsonReport struct {
	SchemaVersion int          `json:"schema_version"`
	Tool          jsonTool     `json:"tool"`
	Project       jsonProject  `json:"project"`
	Settings      jsonSettings `json:"settings"`

	StartedAt       string  `json:"started_at"`
	DurationSeconds float64 `json:"duration_seconds"`
	ExitCode        int     `json:"exit_code"`
	Interrupted     bool    `json:"interrupted"`

	Runs   jsonRuns   `json:"runs"`
	Counts jsonCounts `json:"counts"`

	// DetectableFailureRate is null when no run was usable.
	DetectableFailureRate *float64 `json:"detectable_failure_rate"`

	Tests []jsonTest `json:"tests"`
	Notes []string   `json:"notes"`
}

type jsonTool struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

type jsonProject struct {
	Path     string `json:"path"`
	Language string `json:"language"`
	Target   string `json:"target"`
}

type jsonSettings struct {
	Runs           int     `json:"runs"`
	Workers        int     `json:"workers"`
	Seed           int64   `json:"seed"`
	TimeoutSeconds float64 `json:"timeout_seconds"`
}

type jsonRuns struct {
	Finished int       `json:"finished"`
	Broken   []jsonRun `json:"broken"`
	TimedOut []jsonRun `json:"timed_out"`
}

type jsonRun struct {
	Run    int    `json:"run"`
	Seed   int64  `json:"seed"`
	Reason string `json:"reason,omitempty"`
	Log    string `json:"log,omitempty"`
}

type jsonCounts struct {
	Flaky   int `json:"flaky"`
	Failing int `json:"failing"`
	Stable  int `json:"stable"`
	Skipped int `json:"skipped"`
}

type jsonTest struct {
	Suite  string `json:"suite"`
	Name   string `json:"name"`
	Result string `json:"result"`
	Passed int    `json:"passed"`
	Failed int    `json:"failed"`

	// FailureRate and Interval are null for a test that never ran.
	FailureRate *float64      `json:"failure_rate"`
	Interval    *jsonInterval `json:"interval_95"`

	Messages      []jsonMessage `json:"messages"`
	FailedRuns    []jsonRun     `json:"failed_runs"`
	RepeatCommand string        `json:"repeat_command,omitempty"`
}

type jsonInterval struct {
	Low  float64 `json:"low"`
	High float64 `json:"high"`
}

type jsonMessage struct {
	Pattern string `json:"pattern"`
	Example string `json:"example"`
	Count   int    `json:"count"`
}

// JSON writes the report as JSON.
func JSON(w io.Writer, r Report) error {
	s := r.Summary
	out := jsonReport{
		SchemaVersion:   SchemaVersion,
		Tool:            jsonTool{"seedflake", r.Version},
		Project:         jsonProject{r.Project, r.Language, r.Target},
		Settings:        jsonSettings{r.Runs, r.Workers, r.Seed, r.Timeout.Seconds()},
		StartedAt:       r.StartedAt.UTC().Format(time.RFC3339),
		DurationSeconds: round(r.Duration.Seconds()),
		ExitCode:        r.ExitCode,
		Interrupted:     r.Interrupted,
		Runs:            jsonRuns{s.Runs, problemRuns(s.Broken), problemRuns(s.TimedOut)},
		// Empty lists are written as [] and not as null, which is easier to read
		// from other languages.
		Tests: []jsonTest{},
		Notes: append([]string{}, s.Notes...),
	}
	if runs := s.UsableRuns(); runs > 0 {
		rate := round(analyze.DetectableRate(runs))
		out.DetectableFailureRate = &rate
	}
	for _, group := range []struct {
		verdict analyze.Verdict
		count   *int
	}{
		{analyze.Flaky, &out.Counts.Flaky},
		{analyze.Failing, &out.Counts.Failing},
		{analyze.Stable, &out.Counts.Stable},
		{analyze.Skipped, &out.Counts.Skipped},
	} {
		tests := s.With(group.verdict)
		*group.count = len(tests)
		for _, t := range tests {
			out.Tests = append(out.Tests, r.jsonTest(t))
		}
	}

	encoder := json.NewEncoder(w)
	encoder.SetIndent("", "  ")
	encoder.SetEscapeHTML(false) // keep <n> readable
	return encoder.Encode(out)
}

func (r Report) jsonTest(t analyze.Test) jsonTest {
	out := jsonTest{
		Suite:      t.ID.Suite,
		Name:       t.ID.Name,
		Result:     string(t.Verdict),
		Passed:     t.Passed,
		Failed:     t.Failed,
		Messages:   []jsonMessage{},
		FailedRuns: []jsonRun{},
	}
	if t.Ran() > 0 {
		rate, interval := round(t.FailureRate()), t.Interval()
		out.FailureRate = &rate
		out.Interval = &jsonInterval{round(interval.Low), round(interval.High)}
	}
	for _, m := range t.Messages {
		out.Messages = append(out.Messages, jsonMessage{m.Pattern, m.Example, m.Count})
	}
	for _, run := range t.FailedRuns {
		out.FailedRuns = append(out.FailedRuns, jsonRun{Run: run.Index + 1, Seed: run.Seed, Log: run.Log})
	}
	if t.Failed > 0 {
		out.RepeatCommand = r.repeatCommand(t)
	}
	return out
}

func problemRuns(runs []analyze.ProblemRun) []jsonRun {
	out := []jsonRun{}
	for _, run := range runs {
		out = append(out, jsonRun{run.Index + 1, run.Seed, run.Reason, run.Log})
	}
	return out
}

// round keeps four decimals.
func round(x float64) float64 {
	return math.Round(x*10000) / 10000
}
