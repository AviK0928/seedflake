package report

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/AviK0928/seedflake/internal/analyze"
)

// Other programs read this file, so the test spells out the exact names. If it
// fails because a field was removed or renamed, raise SchemaVersion and update
// docs/report-json.md.
func TestJSON(t *testing.T) {
	r := sampleReport()
	// Keep the expected text short: one test of each kind that differs.
	r.Summary.Tests = append(r.Summary.With(analyze.Flaky), r.Summary.With(analyze.Skipped)...)
	r.Summary.Tests[0].FailedRuns = r.Summary.Tests[0].FailedRuns[:1]

	want := `{
		"schema_version": 1,
		"tool": {"name": "seedflake", "version": "v1.2.3"},
		"project": {"path": "/home/me/shop", "language": "go", "target": ""},
		"settings": {"runs": 20, "workers": 2, "seed": 100, "timeout_seconds": 600},
		"started_at": "2026-12-31T15:04:05Z",
		"duration_seconds": 90,
		"exit_code": 1,
		"interrupted": false,
		"runs": {
			"finished": 20,
			"broken": [{"run": 7, "seed": 106, "reason": "build failed: shop", "log": "logs/run-7.log"}],
			"timed_out": [{"run": 9, "seed": 108, "reason": "stopped at the time limit", "log": "logs/run-9.log"}]
		},
		"counts": {"flaky": 1, "failing": 0, "stable": 0, "skipped": 1},
		"detectable_failure_rate": 0.1459,
		"tests": [
			{
				"suite": "shop",
				"name": "TestCart",
				"result": "flaky",
				"passed": 14,
				"failed": 5,
				"failure_rate": 0.2632,
				"interval_95": {"low": 0.1181, "high": 0.4879},
				"messages": [
					{"pattern": "cart_test.go:9: took <n>ms", "example": "cart_test.go:9: took 3ms", "count": 5}
				],
				"failed_runs": [{"run": 4, "seed": 103, "log": "logs/run-4.log"}],
				"repeat_command": "seedflake run --workers 1 --runs 1 --seed 103"
			},
			{
				"suite": "shop",
				"name": "TestSkip",
				"result": "skipped",
				"passed": 0,
				"failed": 0,
				"failure_rate": null,
				"interval_95": null,
				"messages": [],
				"failed_runs": []
			}
		],
		"notes": ["JUnit 4 tests were not shuffled"]
	}`
	var b bytes.Buffer
	if err := JSON(&b, r); err != nil {
		t.Fatal(err)
	}
	var gotValue, wantValue any
	if err := json.Unmarshal(b.Bytes(), &gotValue); err != nil {
		t.Fatalf("not valid JSON: %v\n%s", err, b.String())
	}
	if err := json.Unmarshal([]byte(want), &wantValue); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotValue, wantValue) {
		t.Errorf("got:\n%s\nwant:\n%s", b.String(), want)
	}
	if !strings.Contains(b.String(), "<n>") {
		t.Error("<n> is not readable in the file")
	}
}

func TestJSONWhenTheFirstRunIsBroken(t *testing.T) {
	var b bytes.Buffer
	if err := JSON(&b, neverWorkedReport()); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"exit_code": 2`, `"detectable_failure_rate": null`, `"tests": []`, `"notes": []`} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("JSON does not contain %s:\n%s", want, b.String())
		}
	}
}
