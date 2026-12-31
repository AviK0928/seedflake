package golang

import (
	"bytes"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AviK0928/seedflake/internal/adapter"
)

// The recordings in testdata are real go test output, made by
// testdata/record.sh from the packages in testdata/src.

const srcPath = "github.com/AviK0928/seedflake/internal/adapter/golang/testdata/src/"

// outcome is the part of a TestResult that these tests compare.
type outcome struct {
	status  adapter.Status
	message string
}

func TestParseOutcomes(t *testing.T) {
	const (
		passed  = adapter.StatusPassed
		failed  = adapter.StatusFailed
		skipped = adapter.StatusSkipped
	)
	tests := []struct {
		file string
		want map[string]outcome // keys are "package name", as built by outcomes
	}{
		{"mixed.json", map[string]outcome{
			"mixed TestPass":        {passed, ""},
			"mixed TestFail":        {failed, "mixed_test.go:10: wrong total"},
			"mixed TestSkip":        {skipped, ""},
			"mixed TestParent/good": {passed, ""},
			"mixed TestParent/bad":  {failed, "mixed_test.go:19: bad subtest"},
			// No TestParent: it failed only because TestParent/bad did.
			"mixed ": {passed, ""},
		}},
		{"hang.json", map[string]outcome{
			"hang TestQuick":        {passed, ""},
			"hang TestHang/forever": {failed, "timed out"},
			// No TestWaiting: it never got its turn.
			"hang ": {passed, ""},
		}},
		{"crash.json", map[string]outcome{
			"crash TestExit":           {failed, "the test process exited during this test"},
			"crash ":                   {passed, ""},
			"panics TestTable/nil_map": {failed, "panic: assignment to entry in nil map"},
			"panics ":                  {passed, ""},
			"parallel ":                {failed, "the test process exited (2 tests were running)"},
			"outside ":                 {failed, "cannot reach the database"},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.file, func(t *testing.T) {
			result := parseFile(t, filepath.Join("testdata", tt.file), adapter.ProcResult{ExitCode: 1})
			if result.Broken {
				t.Fatalf("run is broken: %s", result.BrokenReason)
			}
			if got := outcomes(result); !maps.Equal(got, tt.want) {
				t.Errorf("got  %v\nwant %v", got, tt.want)
			}
		})
	}
}

func TestParseCompileErrorIsBroken(t *testing.T) {
	result := parseFile(t, "testdata/compile.json", adapter.ProcResult{ExitCode: 1})

	if !result.Broken {
		t.Fatal("run is not broken")
	}
	if !strings.Contains(result.BrokenReason, srcPath+"compile") {
		t.Errorf("BrokenReason = %q, want it to name the package", result.BrokenReason)
	}
	if !strings.Contains(result.BrokenOutput, `cannot use "ten"`) {
		t.Errorf("BrokenOutput = %q, want the compiler's error", result.BrokenOutput)
	}
}

// A run that we kill has no closing events and may end in the middle of a line.
func TestParseKilledRun(t *testing.T) {
	recorded, err := os.ReadFile("testdata/hang.json")
	if err != nil {
		t.Fatal(err)
	}
	i := bytes.Index(recorded, []byte("panic: test timed out"))
	if i < 0 {
		t.Fatal("hang.json has no timeout in it")
	}
	path := writeFile(t, string(recorded[:i]))

	result := parseFile(t, path, adapter.ProcResult{ExitCode: -1, TimedOut: true})
	want := map[string]outcome{
		"hang TestQuick":        {adapter.StatusPassed, ""},
		"hang TestHang/forever": {adapter.StatusFailed, adapter.MessageTimedOut},
	}
	if got := outcomes(result); !maps.Equal(got, want) {
		t.Errorf("got  %v\nwant %v", got, want)
	}
}

func TestParseRunWithoutTests(t *testing.T) {
	noTestFiles := `{"Action":"start","Package":"p"}
{"Action":"output","Package":"p","Output":"?   \tp\t[no test files]\n"}
{"Action":"skip","Package":"p","Elapsed":0}
`
	tests := []struct {
		name       string
		stdout     string
		exitCode   int
		wantReason string
	}{
		{"no output", "", 1, "go test ended without any test results"},
		{"not JSON", "something else\n", 1, "go test ended without any test results"},
		{"no test files", noTestFiles, 0, "go test found no tests to run"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := parseFile(t, writeFile(t, tt.stdout), adapter.ProcResult{ExitCode: tt.exitCode})
			if !result.Broken || result.BrokenReason != tt.wantReason {
				t.Errorf("Broken = %t, BrokenReason = %q, want true, %q", result.Broken, result.BrokenReason, tt.wantReason)
			}
		})
	}
}

// Go allows output lines of any length, and bufio.Scanner would stop at 64 KB.
func TestParseLongLine(t *testing.T) {
	long := strings.Repeat("x", 1<<20)
	result := parseFile(t, writeFile(t, `{"Action":"run","Package":"p","Test":"TestBig"}
{"Action":"output","Package":"p","Test":"TestBig","Output":"`+long+`\n"}
{"Action":"pass","Package":"p","Test":"TestBig","Elapsed":0.5}
{"Action":"pass","Package":"p","Elapsed":0.5}
`), adapter.ProcResult{})

	if got := outcomes(result)["p TestBig"].status; got != adapter.StatusPassed {
		t.Errorf("status = %q, want passed", got)
	}
}

func TestParseDropsExcessOutput(t *testing.T) {
	line := `{"Action":"output","Package":"p","Test":"TestNoisy","Output":"` + strings.Repeat("x", 1000) + `\n"}` + "\n"
	result := parseFile(t, writeFile(t, `{"Action":"run","Package":"p","Test":"TestNoisy"}`+"\n"+
		strings.Repeat(line, 1000)+`{"Action":"fail","Package":"p","Test":"TestNoisy"}`+"\n"), adapter.ProcResult{ExitCode: 1})

	if got := len(result.Tests[0].Output); got < maxText || got > maxText+100 {
		t.Errorf("kept %d bytes of output, want about %d", got, maxText)
	}
}

func TestFailureMessages(t *testing.T) {
	line := func(outputType, output string) event {
		return event{Action: "output", Output: output, OutputType: outputType}
	}
	tests := []struct {
		name  string
		lines []event
		want  string
	}{
		{"one line", []event{line("error", "    a_test.go:5: got 1, want 2\n")}, "a_test.go:5: got 1, want 2"},
		{"several lines", []event{
			line("error", "    a_test.go:5: got:\n"),
			line("error-continue", "          1\n"),
			line("error-continue", "        want:   2\n"),
			line("error", "    a_test.go:6: another error\n"),
			line("error-continue", "        with more\n"),
		}, "a_test.go:5: got: 1 want: 2"},
		{"testify", []event{ // recorded from assert.Equal
			line("error", "    t_test.go:5: \n"),
			line("error-continue", "        \tError Trace:\t/tmp/t/t_test.go:5\n"),
			line("error-continue", "        \t            \t\t\t\t/tmp/t/helper.go:9\n"),
			line("error-continue", "        \tError:      \tNot equal: \n"),
			line("error-continue", "        \t            \texpected: \"a\"\n"),
			line("error-continue", "        \t            \tactual  : \"b\"\n"),
			line("error-continue", "        \t            \t\n"),
			line("error-continue", "        \t            \tDiff:\n"),
			line("error-continue", "        \t            \t--- Expected\n"),
			line("error-continue", "        \tTest:       \tTestStr\n"),
		}, `t_test.go:5: Not equal: expected: "a" actual : "b"`},
		{"error before panic", []event{
			line("", "panic: boom [recovered, repanicked]\n"),
			line("error", "    a_test.go:5: bad\n"),
		}, "a_test.go:5: bad"},
		{"panic before other output", []event{
			line("", "connecting\n"),
			line("", "panic: boom [recovered, repanicked]\n"),
		}, "panic: boom"},
		{"only other output", []event{line("frame", "=== RUN   TestA\n"), line("", "connecting\n")}, "connecting"},
		{"nothing", nil, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var c capture
			for _, e := range tt.lines {
				c.write(e)
			}
			if got := c.message(); got != tt.want {
				t.Errorf("got  %q\nwant %q", got, tt.want)
			}
		})
	}
}

func TestWriteLog(t *testing.T) {
	stdout := writeFile(t, `{"Action":"start","Package":"a"}
{"Action":"output","Package":"a","Output":"=== RUN   TestA\n"}
{"Action":"output","Package":"b","Output":"open /tmp/w1/app/x.txt: failed\n"}
{"Action":"output","Package":"b","Output":"more\n"}
not JSON
{"Action":"output","Package":"a","Output":"done\n"}
{"Action":"outp`)
	stderr := writeFile(t, "a warning\n")
	run := adapter.RunSpec{Workspace: "/tmp/w1/app", ProjectDir: "/home/me/app"}

	var got bytes.Buffer
	if err := (Adapter{}).WriteLog(&got, run, adapter.ProcResult{StdoutPath: stdout, StderrPath: stderr}); err != nil {
		t.Fatal(err)
	}
	want := `
##### package a
=== RUN   TestA

##### package b
open /home/me/app/x.txt: failed
more
not JSON

##### package a
done
a warning
`
	if got.String() != want {
		t.Errorf("got:\n%s\nwant:\n%s", got.String(), want)
	}
}

func TestParseTruncatedRunIsBroken(t *testing.T) {
	result := parseFile(t, "testdata/mixed.json", adapter.ProcResult{ExitCode: 1, Truncated: true})
	if !result.Broken || !strings.Contains(result.BrokenReason, "too much output") {
		t.Errorf("Broken = %t, BrokenReason = %q", result.Broken, result.BrokenReason)
	}
}

// parseFile parses the recording at path. A missing file is a test failure.
func parseFile(t *testing.T, path string, out adapter.ProcResult) adapter.RunResult {
	t.Helper()
	out.StdoutPath = path
	out.StderrPath = os.DevNull
	result, err := Adapter{}.Parse(adapter.RunSpec{}, out)
	if err != nil {
		t.Fatalf("%v (to create the recordings, run: sh internal/adapter/golang/testdata/record.sh)", err)
	}
	return result
}

func writeFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "stdout.json")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// outcomes indexes the results by "package name", with srcPath left out.
func outcomes(result adapter.RunResult) map[string]outcome {
	m := map[string]outcome{}
	for _, r := range result.Tests {
		key := strings.TrimPrefix(r.ID.Suite, srcPath) + " " + r.ID.Name
		m[key] = outcome{r.Status, r.Message}
	}
	return m
}
