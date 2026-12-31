package python

import (
	"bytes"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/AviK0928/seedflake/internal/adapter"
)

// The recordings in testdata are what the plugin really wrote, made by
// testdata/record.sh from the tests in testdata/src.

// outcome is the part of a TestResult that these tests compare.
type outcome struct {
	status  adapter.Status
	message string
}

const (
	passed  = adapter.StatusPassed
	failed  = adapter.StatusFailed
	skipped = adapter.StatusSkipped
)

func TestParseOutcomes(t *testing.T) {
	tests := []struct {
		file string
		out  adapter.ProcResult
		want map[string]outcome // keys are "suite name"
	}{
		{"outcomes.jsonl", adapter.ProcResult{ExitCode: 1}, map[string]outcome{
			"test_outcomes.py test_pass":           {passed, ""},
			"test_outcomes.py test_fail":           {failed, "test_outcomes.py:11: assert (1 + 1) == 3"},
			"test_outcomes.py test_skip":           {skipped, ""},
			"test_outcomes.py test_text[good]":     {passed, ""},
			"test_outcomes.py test_text[bad]":      {failed, "test_outcomes.py:20: AssertionError: assert 'bad' != 'bad'"},
			"test_outcomes.py test_text[a::b]":     {passed, ""},
			"test_outcomes.py test_setup_error":    {failed, "setup: conftest.py:6: RuntimeError: cannot connect"},
			"test_outcomes.py test_teardown_error": {failed, "teardown: conftest.py:12: RuntimeError: file is still open"},
			// Its shared fixture failed, not the test.
			"test_outcomes.py test_database":            {passed, ""},
			"conftest.py ":                              {failed, "shared teardown of fixture 'database': conftest.py:18: RuntimeError: cannot close the database"},
			"test_outcomes.py test_xfail":               {passed, ""},
			"test_outcomes.py test_xfail_passes":        {passed, ""},
			"test_outcomes.py test_xfail_strict_passes": {failed, "[XPASS(strict)] bug 12"},
			"test_outcomes.py test_xfail_not_run":       {skipped, ""},
			"test_outcomes.py TestCart::test_total":     {failed, "test_outcomes.py:58: AssertionError: 1 != 2"},
		}},
		{"hang.jsonl", adapter.ProcResult{ExitCode: -1, TimedOut: true}, map[string]outcome{
			"test_hang.py test_quick": {passed, ""},
			"test_hang.py test_hangs": {failed, "timed out"},
		}},
		{"hang_teardown.jsonl", adapter.ProcResult{ExitCode: -1, TimedOut: true}, map[string]outcome{
			"test_hang.py test_hangs_in_teardown": {failed, "timed out"},
		}},
		{"crash.jsonl", adapter.ProcResult{ExitCode: 1}, map[string]outcome{
			"test_crash.py test_before": {passed, ""},
			"test_crash.py test_exits":  {failed, "the test process exited during this test"},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.file, func(t *testing.T) {
			result := parse(t, readFile(t, tt.file), tt.out)
			if result.Broken {
				t.Fatalf("run is broken: %s", result.BrokenReason)
			}
			got := map[string]outcome{}
			for _, r := range result.Tests {
				if r.ID.Name == "" && r.Status == passed {
					continue // which of these exist depends on the pytest version
				}
				got[r.ID.Suite+" "+r.ID.Name] = outcome{r.Status, r.Message}
			}
			if !maps.Equal(got, tt.want) {
				t.Errorf("got  %v\nwant %v", got, tt.want)
			}
		})
	}
}

func TestParseKeepsTheOutputOfAFailure(t *testing.T) {
	result := parse(t, readFile(t, "outcomes.jsonl"), adapter.ProcResult{ExitCode: 1})
	i := slices.IndexFunc(result.Tests, func(r adapter.TestResult) bool { return r.ID.Name == "test_fail" })
	if i < 0 || !strings.Contains(result.Tests[i].Output, "assert 1 + 1 == 3") {
		t.Errorf("no traceback for test_fail in %+v", result.Tests)
	}
}

func TestParseNotesATestThatShouldFailButPassed(t *testing.T) {
	result := parse(t, readFile(t, "outcomes.jsonl"), adapter.ProcResult{ExitCode: 1})
	if len(result.Notes) != 1 || !strings.HasPrefix(result.Notes[0], "test_outcomes.py::test_xfail_passes is marked xfail") {
		t.Errorf("Notes = %q", result.Notes)
	}
}

// A run can be killed while the plugin writes a line, so every possible cut must
// give a sensible result.
func TestParseEventsCutAnywhere(t *testing.T) {
	events := readFile(t, "hang.jsonl")
	for n := range len(events) {
		result := parse(t, events[:n], adapter.ProcResult{ExitCode: -1, TimedOut: true})
		if lines := bytes.Count(events[:n], []byte("\n")); result.Broken != (lines == 0) {
			t.Fatalf("after %d bytes: Broken = %t with %d complete lines", n, result.Broken, lines)
		}
		for _, r := range result.Tests {
			if r.Status == failed && r.Message != adapter.MessageTimedOut {
				t.Fatalf("after %d bytes: %+v", n, r)
			}
		}
	}
}

func TestParseBrokenRuns(t *testing.T) {
	tests := []struct {
		name       string
		events     string
		out        adapter.ProcResult
		stderr     string
		wantReason string
		wantOutput string
	}{
		{"import error", string(readFile(t, "collect.jsonl")), adapter.ProcResult{ExitCode: 2}, "",
			"pytest could not load test_bad_import.py", "No module named 'package_that_does_not_exist'"},
		{"tests ran although a file did not load",
			`{"event":"collect_error","id":"a.py","output":"boom"}` + "\n" + `{"event":"collect_error","id":"b.py"}` + "\n" + `{"event":"start","id":"c.py::test"}` + "\n",
			adapter.ProcResult{ExitCode: 1}, "", "pytest could not load a.py and 1 more", "boom"},
		{"internal error", `{"event":"start","id":"c.py::test"}` + "\n" + `{"event":"internal_error","output":"a plugin failed"}` + "\n",
			adapter.ProcResult{ExitCode: 3}, "", "pytest crashed with an internal error", "a plugin failed"},
		{"no pytest", "", adapter.ProcResult{ExitCode: 1}, "/usr/bin/python3: No module named pytest\n",
			"pytest is not installed for python3", "No module named pytest"},
		{"no tests", "", adapter.ProcResult{ExitCode: 5}, "", "pytest found no tests to run", ""},
		{"bad option", "", adapter.ProcResult{ExitCode: 4}, "error: unrecognized arguments: --nope\n",
			"pytest ended before running any tests", "--nope"},
		{"stopped while loading", "", adapter.ProcResult{ExitCode: -1, TimedOut: true}, "",
			"the time limit was reached before the first test started", "Current thread"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := parseWith(t, []byte(tt.events), tt.stderr, tt.out)
			if !result.Broken || result.BrokenReason != tt.wantReason {
				t.Errorf("Broken = %t, BrokenReason = %q, want %q", result.Broken, result.BrokenReason, tt.wantReason)
			}
			if !strings.Contains(result.BrokenOutput, tt.wantOutput) {
				t.Errorf("BrokenOutput = %q, want it to contain %q", result.BrokenOutput, tt.wantOutput)
			}
		})
	}
}

func TestWriteLog(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	write(stacksFile, "stuck in /work/app/test_a.py\n")
	run := adapter.RunSpec{ScratchDir: dir, Workspace: "/work/app", ProjectDir: "/home/me/app"}
	out := adapter.ProcResult{StdoutPath: write("stdout", "/work/app/test_a.py F\nno newline"), StderrPath: write("stderr", ""), TimedOut: true}

	var log strings.Builder
	if err := (Adapter{}).WriteLog(&log, run, out); err != nil {
		t.Fatal(err)
	}
	want := "/home/me/app/test_a.py F\nno newline\n\n" +
		"##### where each thread was when the run was stopped\nstuck in /home/me/app/test_a.py\n"
	if log.String() != want {
		t.Errorf("log = %q, want %q", log.String(), want)
	}
}

func readFile(t *testing.T, name string) []byte {
	t.Helper()
	content, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return content
}

func parse(t *testing.T, events []byte, out adapter.ProcResult) adapter.RunResult {
	t.Helper()
	return parseWith(t, events, "", out)
}

// parseWith runs Parse on a scratch folder with the given events. With no events
// there is no file, as when pytest never loaded the plugin.
func parseWith(t *testing.T, events []byte, stderr string, out adapter.ProcResult) adapter.RunResult {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{"stdout": "", "stderr": stderr, stacksFile: "Current thread 0x1:\n"}
	if len(events) > 0 {
		files[eventsFile] = string(events)
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	out.StdoutPath, out.StderrPath = filepath.Join(dir, "stdout"), filepath.Join(dir, "stderr")
	result, err := Adapter{}.Parse(adapter.RunSpec{ScratchDir: dir, ProjectDir: dir}, out)
	if err != nil {
		t.Fatal(err)
	}
	return result
}
