package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/AviK0928/seedflake/internal/analyze"
)

const examplePath = "../../examples/go-flaky"

// runProgram calls run and returns everything it produced. args excludes the
// program's name.
func runProgram(t *testing.T, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code = run(context.Background(), append([]string{"seedflake"}, args...), &out, &errOut)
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
	out := t.TempDir()
	code, stdout, stderr := runProgram(t, "run", examplePath, "--seed", "100", "--runs", "8", "--out", out)
	if code != exitFlaky {
		t.Errorf("exit code = %d, want %d", code, exitFlaky)
	}
	repeat := "seedflake run " + examplePath + " --out " + shellQuote(out)
	for _, want := range []string{
		"seedflake: 2 flaky tests in 8 runs\n2 flaky, 1 failing, 5 stable, 1 skipped\n",
		"  example.com/go-flaky TestRegistryStartsEmpty\n    failed 4 of 8 runs: 50%,",
		"      4x  users_test.go:51: Count() = 1, want 0\n",
		"    repeat: " + repeat + " --seed 101 --runs 1\n",
		"  example.com/go-flaky TestSometimesSlow\n    failed 2 of 8 runs: 25%,",
		"Failing every time\n  example.com/go-flaky TestAlwaysFails\n",
		"  " + repeat + " --seed 100 --runs 8 --workers 1\n",
	} {
		checkOutput(t, "stdout", stdout, want)
	}
	for _, stable := range []string{"TestIsAdult", "TestRegister\n"} {
		if strings.Contains(stdout, stable) {
			t.Errorf("stdout lists %q, which is stable:\n%s", stable, stdout)
		}
	}
	checkOutput(t, "stderr", stderr, "8/8 runs, 2 flaky so far")

	log, err := os.ReadFile(filepath.Join(out, "logs", "run-002-seed-101.log"))
	if err != nil {
		t.Fatal(err)
	}
	checkOutput(t, "log", string(log), "--- FAIL: TestRegistryStartsEmpty")
}

const (
	testHeader = "package app\n\nimport (\n\t\"flag\"\n\t\"testing\"\n)\n\n"
	passing    = "func TestPasses(t *testing.T) {}\n"
	failing    = "func TestFails(t *testing.T) { t.Error(\"always\") }\n"
	// Fails for odd seeds, so with two runs it always passes once and fails once.
	flaky = "func TestFlaky(t *testing.T) {\n" +
		"\tseed := flag.Lookup(\"test.shuffle\").Value.String()\n" +
		"\tif (seed[len(seed)-1]-'0')%2 == 1 {\n\t\tt.Error(\"odd seed\")\n\t}\n}\n"
)

// Builds the real program and runs it as a user or a CI job would, once for
// each exit code.
func TestProgramExitCodes(t *testing.T) {
	program := filepath.Join(t.TempDir(), "seedflake")
	if out, err := exec.Command("go", "build", "-o", program, ".").CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	tests := []struct {
		name  string
		tests string // the project's test code
		want  int
	}{
		{"0, all tests are stable", passing, 0},
		{"1, a test is flaky", passing + failing + flaky, 1},
		{"2, the project does not compile", "func TestBroken(t *testing.T) { undefined() }\n", 2},
		{"3, a test always fails", passing + failing, 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			project := t.TempDir()
			writeFile(t, filepath.Join(project, "go.mod"), "module app\n\ngo 1.24.0\n")
			// Mention flag, so that every variant uses its import.
			writeFile(t, filepath.Join(project, "app_test.go"), testHeader+"var _ = flag.Lookup\n\n"+tt.tests)

			cmd := exec.Command(program, "run", "--runs", "2", "--seed", "10")
			cmd.Dir = project
			output, _ := cmd.CombinedOutput() // an exit code other than 0 is an error
			if got := cmd.ProcessState.ExitCode(); got != tt.want {
				t.Errorf("exit code = %d, want %d\n%s", got, tt.want, output)
			}

			// The reports are written whatever the result, and agree with it.
			folder := filepath.Join(project, ".seedflake")
			content, err := os.ReadFile(filepath.Join(folder, "report.json"))
			if err != nil {
				t.Fatal(err)
			}
			var report struct {
				ExitCode int `json:"exit_code"`
			}
			if err := json.Unmarshal(content, &report); err != nil {
				t.Fatal(err)
			}
			if report.ExitCode != tt.want {
				t.Errorf("exit_code in report.json = %d, want %d", report.ExitCode, tt.want)
			}
			if _, err := os.Stat(filepath.Join(folder, "report.md")); err != nil {
				t.Error(err)
			}

			// Logs are kept for failing runs only.
			logs, err := filepath.Glob(filepath.Join(folder, "logs", "*.log"))
			if err != nil || (len(logs) > 0) != (tt.want != 0) {
				t.Errorf("logs: %v, %v", logs, err)
			}
		})
	}
}

func TestProgramExitCodeForBadFlags(t *testing.T) {
	project := t.TempDir()
	writeFile(t, filepath.Join(project, "go.mod"), "module app\n\ngo 1.24.0\n")
	if code, _, _ := runProgram(t, "run", project, "--runs", "many"); code != exitCannotRun {
		t.Errorf("exit code = %d, want %d", code, exitCannotRun)
	}
	if _, err := os.Stat(filepath.Join(project, ".seedflake")); err == nil {
		t.Error("a report folder was created for a command that never ran")
	}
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
	if strings.Contains(stderr, "2/5 runs") {
		t.Error("the broken build was repeated")
	}
}

// A real Go test that starts a child process and then hangs. The child shares
// the test's output, which on its own would keep go test waiting.
const hangingTest = `package hang

import (
	"os"
	"os/exec"
	"strconv"
	"testing"
)

func TestHang(t *testing.T) {
	child := exec.Command("sleep", "300")
	child.Stdout = os.Stdout
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(%q, []byte(strconv.Itoa(child.Process.Pid)), 0o644)
	select {}
}
`

func TestRunKillsTheChildrenOfAHangingTest(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	pidFile := filepath.Join(t.TempDir(), "child")
	writeFile(t, filepath.Join(dir, "go.mod"), "module hang\n\ngo 1.24.0\n")
	writeFile(t, filepath.Join(dir, "hang_test.go"), fmt.Sprintf(hangingTest, pidFile))
	// Compile the standard library first, so that the time limit is spent on
	// the test and not on the compiler.
	warmUp := exec.Command("go", "test", "-run=^$", ".")
	warmUp.Dir = dir
	if out, err := warmUp.CombinedOutput(); err != nil {
		t.Fatalf("go test: %v\n%s", err, out)
	}

	code, stdout, _ := runProgram(t, "run", dir, "--runs", "1", "--timeout", "10s")
	if code != exitFailing {
		t.Errorf("exit code = %d, want %d", code, exitFailing)
	}
	checkOutput(t, "stdout", stdout, "hang TestHang\n")
	checkOutput(t, "stdout", stdout, "timed out\n")

	checkProcessEnded(t, pidFile)
}

// checkProcessEnded checks that the process whose ID is in pidFile is gone.
func checkProcessEnded(t *testing.T, pidFile string) {
	t.Helper()
	pid, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	// A state of Z is a zombie: dead, but not yet noticed by its parent.
	out, _ := exec.Command("ps", "-o", "stat=", "-p", string(pid)).Output()
	if state := strings.TrimSpace(string(out)); state != "" && !strings.HasPrefix(state, "Z") {
		t.Errorf("the child is still running (state %s)", state)
	}
}

// cancelWriter calls cancel once text has been written to it.
type cancelWriter struct {
	bytes.Buffer
	text   string
	cancel context.CancelFunc
}

func (w *cancelWriter) Write(p []byte) (int, error) {
	n, err := w.Buffer.Write(p)
	if strings.Contains(w.String(), w.text) {
		w.cancel()
	}
	return n, err
}

func TestRunInterrupted(t *testing.T) {
	temp := t.TempDir()
	t.Setenv("TMPDIR", temp)
	before := runtime.NumGoroutine()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	var stdout bytes.Buffer
	stderr := &cancelWriter{text: "4/500 runs", cancel: cancel}
	args := []string{"seedflake", "run", examplePath, "--seed", "100", "--runs", "500", "--workers", "3", "--out", t.TempDir()}
	code := run(ctx, args, &stdout, stderr)

	if code != exitFlaky {
		t.Errorf("exit code = %d, want %d", code, exitFlaky)
	}
	checkOutput(t, "stdout", stdout.String(), "TestSometimesSlow")
	checkOutput(t, "stderr", stderr.String(), "of 500 runs.")

	left, err := filepath.Glob(filepath.Join(temp, "*"))
	if err != nil || len(left) > 0 {
		t.Errorf("left in the temporary folder: %v, %v", left, err)
	}
	for deadline := time.Now().Add(5 * time.Second); runtime.NumGoroutine() > before; {
		if time.Now().After(deadline) {
			t.Fatalf("%d goroutines, want %d", runtime.NumGoroutine(), before)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestExitCode(t *testing.T) {
	flaky := analyze.Test{Verdict: analyze.Flaky}
	failing := analyze.Test{Verdict: analyze.Failing}
	stable := analyze.Test{Verdict: analyze.Stable}
	oneRun := []analyze.ProblemRun{{}}
	tests := []struct {
		name        string
		summary     analyze.Summary
		interrupted bool
		want        int
	}{
		{"clean", analyze.Summary{Runs: 2, Tests: []analyze.Test{stable}}, false, 0},
		{"flaky", analyze.Summary{Runs: 2, Tests: []analyze.Test{flaky, stable}}, false, 1},
		{"failing", analyze.Summary{Runs: 2, Tests: []analyze.Test{failing, stable}}, false, 3},
		{"flaky wins over failing", analyze.Summary{Runs: 2, Tests: []analyze.Test{flaky, failing}}, false, 1},
		{"no usable run", analyze.Summary{Runs: 1, Broken: oneRun}, false, 2},
		{"some runs broke", analyze.Summary{Runs: 2, Broken: oneRun, Tests: []analyze.Test{stable}}, false, 1},
		{"some runs timed out", analyze.Summary{Runs: 2, TimedOut: oneRun, Tests: []analyze.Test{stable}}, false, 1},
		{"every run timed out, one test hangs", analyze.Summary{Runs: 1, TimedOut: oneRun, Tests: []analyze.Test{failing}}, false, 3},
		{"every run timed out, no test to blame", analyze.Summary{Runs: 1, TimedOut: oneRun, Tests: []analyze.Test{stable}}, false, 2},
		{"interrupted while clean", analyze.Summary{Runs: 2, Tests: []analyze.Test{stable}}, true, 2},
		{"interrupted after finding a flaky test", analyze.Summary{Runs: 2, Tests: []analyze.Test{flaky}}, true, 1},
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
