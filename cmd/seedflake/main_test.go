package main

import (
	"bytes"
	"context"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AviK0928/seedflake/internal/analyze"
)

const examplePath = "../../examples/go-flaky"

// runProgram calls run and returns everything it produced.
func runProgram(t *testing.T, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code = run(context.Background(), args, &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestRunWithoutTests(t *testing.T) {
	empty := t.TempDir()
	tests := []struct {
		name       string
		args       []string
		wantCode   int
		wantStdout string // part of stdout; empty means stdout must be empty
		wantStderr string // part of stderr; empty means stderr must be empty
	}{
		{"version", []string{"--version"}, 0, "seedflake ", ""},
		{"help", []string{"--help"}, 0, "Usage:", ""},
		{"run help", []string{"run", "--help"}, 0, "Exit codes:", ""},
		{"no arguments", nil, 2, "", "Usage:"},
		{"unknown command", []string{"hunt"}, 2, "", `unknown command or flag "hunt"`},
		{"bad flag value", []string{"run", empty, "--runs", "0"}, 2, "", "--runs must be at least 1"},
		{"unknown project", []string{"run", empty}, 2, "", "no supported project found"},
		{"language not supported yet", []string{"run", empty, "--lang", "java"}, 2, "", "java projects are not supported yet"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, stdout, stderr := runProgram(t, tt.args...)
			if code != tt.wantCode {
				t.Errorf("exit code = %d, want %d", code, tt.wantCode)
			}
			checkOutput(t, "stdout", stdout, tt.wantStdout)
			checkOutput(t, "stderr", stderr, tt.wantStderr)
		})
	}
}

// The whole program on the example project. Seeds 100 to 107 are fixed, so the
// result is always the same.
func TestRunFindsFlakyTests(t *testing.T) {
	code, stdout, stderr := runProgram(t, "run", examplePath, "--seed", "100", "--runs", "8")
	if code != exitFlaky {
		t.Errorf("exit code = %d, want %d", code, exitFlaky)
	}
	for _, want := range []string{
		"flaky    4/8      101         example.com/go-flaky TestRegistryStartsEmpty\n",
		"flaky    2/8      100         example.com/go-flaky TestSometimesSlow\n",
		"failing  8/8      100         example.com/go-flaky TestAlwaysFails\n",
		"8 runs: 2 flaky, 1 failing, 5 stable, 1 skipped\n",
	} {
		checkOutput(t, "stdout", stdout, want)
	}
	for _, stable := range []string{"TestIsAdult", "TestRegister\n"} {
		if strings.Contains(stdout, stable) {
			t.Errorf("stdout lists %q, which is stable:\n%s", stable, stdout)
		}
	}
	checkOutput(t, "stderr", stderr, "run 8/8  seed 107  ")
}

func TestRunStopsWhenTheProjectDoesNotCompile(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "go.mod"), "module broken\n\ngo 1.24.0\n")
	writeFile(t, filepath.Join(dir, "a_test.go"), "package broken\n\nvar x int = \"ten\"\n")

	code, stdout, stderr := runProgram(t, "run", dir, "--runs", "5")
	if code != exitCannotRun {
		t.Errorf("exit code = %d, want %d", code, exitCannotRun)
	}
	checkOutput(t, "stdout", stdout, `cannot use "ten"`)
	if strings.Contains(stderr, "run 2/5") {
		t.Error("the broken build was repeated")
	}
}

func TestExitCode(t *testing.T) {
	flaky := analyze.Test{Verdict: analyze.Flaky}
	failing := analyze.Test{Verdict: analyze.Failing}
	stable := analyze.Test{Verdict: analyze.Stable}
	tests := []struct {
		name        string
		summary     analyze.Summary
		interrupted bool
		want        int
	}{
		{"clean", analyze.Summary{Tests: []analyze.Test{stable}}, false, 0},
		{"flaky", analyze.Summary{Tests: []analyze.Test{flaky, stable}}, false, 1},
		{"failing", analyze.Summary{Tests: []analyze.Test{failing, stable}}, false, 3},
		{"flaky wins over failing", analyze.Summary{Tests: []analyze.Test{flaky, failing}}, false, 1},
		{"some runs broke", analyze.Summary{Broken: []analyze.BrokenRun{{}}, Tests: []analyze.Test{stable}}, false, 1},
		{"interrupted while clean", analyze.Summary{Tests: []analyze.Test{stable}}, true, 2},
		{"interrupted after finding a flaky test", analyze.Summary{Tests: []analyze.Test{flaky}}, true, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := exitCode(tt.summary, tt.interrupted); got != tt.want {
				t.Errorf("exit code = %d, want %d", got, tt.want)
			}
		})
	}
}

// The help text is written by hand, so check that no flag is missing from it.
func TestRunUsageListsEveryFlag(t *testing.T) {
	newRunFlags(&config{}).VisitAll(func(f *flag.Flag) {
		if !strings.Contains(runUsage, "\n  --"+f.Name+" ") {
			t.Errorf("--%s is missing from the help text", f.Name)
		}
	})
}

func checkOutput(t *testing.T, name, got, want string) {
	t.Helper()
	if want == "" && got != "" {
		t.Errorf("%s = %q, want nothing", name, got)
	}
	if !strings.Contains(got, want) {
		t.Errorf("%s does not contain %q:\n%s", name, want, got)
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
