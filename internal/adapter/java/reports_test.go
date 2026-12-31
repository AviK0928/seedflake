package java

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/AviK0928/seedflake/internal/adapter"
)

// The reports in testdata/reports are real, made by testdata/record.sh from the
// project in testdata/src.

const (
	passed  = adapter.StatusPassed
	failed  = adapter.StatusFailed
	skipped = adapter.StatusSkipped
)

// outcome is the part of a TestResult that these tests compare.
type outcome struct {
	status  adapter.Status
	message string
}

func outcomes(result adapter.RunResult) map[string]outcome {
	got := map[string]outcome{}
	for _, r := range result.Tests {
		got[r.ID.Suite+" "+r.ID.Name] = outcome{r.Status, r.Message}
	}
	return got
}

func TestParseRecordedReports(t *testing.T) {
	workspace := t.TempDir()
	write(t, filepath.Join(workspace, "pom.xml"), "")
	for _, module := range []string{"core", "legacy"} {
		write(t, filepath.Join(workspace, module, "pom.xml"), "")
		if err := os.CopyFS(filepath.Join(workspace, module, "target/surefire-reports"), os.DirFS(filepath.Join("testdata/reports", module))); err != nil {
			t.Fatal(err)
		}
	}
	result := parse(t, workspace, "", adapter.ProcResult{})
	if result.Broken {
		t.Fatalf("run is broken: %s", result.BrokenReason)
	}
	want := map[string]outcome{
		"core:com.example.OutcomesTest passes":            {passed, ""},
		"core:com.example.OutcomesTest fails":             {failed, "OutcomesTest.java:18: expected: <3> but was: <2>"},
		"core:com.example.OutcomesTest throwsAnException": {failed, "OutcomesTest.java:23: IllegalStateException: cannot connect"},
		"core:com.example.OutcomesTest skipped":           {skipped, ""},
		"core:com.example.OutcomesTest$Inner failsInside": {failed, "OutcomesTest.java:35: expected: <a> but was: <b>"},
		"core:com.example.OutcomesTest ":                  {passed, ""},
		"core:com.example.OutcomesTest$Inner ":            {passed, ""},
		// @BeforeAll failed, so there is no test to blame.
		"core:com.example.SetupTest ": {failed, "SetupTest.java:10: IllegalStateException: no database"},
		// The same class name in two modules.
		"core:com.example.SameNameTest test":   {passed, ""},
		"core:com.example.SameNameTest ":       {passed, ""},
		"legacy:com.example.SameNameTest test": {failed, "SameNameTest.java:11: only in legacy"},
		"legacy:com.example.SameNameTest ":     {passed, ""},
		// Passed on a retry, which does not count.
		"legacy:com.example.RetriedTest passesTheSecondTime": {failed, "RetriedTest.java:15: attempt 1"},
		"legacy:com.example.RetriedTest ":                    {passed, ""},
	}
	if got := outcomes(result); !maps.Equal(got, want) {
		t.Errorf("got  %v\nwant %v", got, want)
	}

	i := slices.IndexFunc(result.Tests, func(r adapter.TestResult) bool { return r.ID.Name == "fails" })
	for _, want := range []string{"at com.example.OutcomesTest.fails", "printed by the test"} {
		if !strings.Contains(result.Tests[i].Output, want) {
			t.Errorf("Output = %q, want it to contain %q", result.Tests[i].Output, want)
		}
	}
}

func TestParseTimeouts(t *testing.T) {
	const report = `<testsuite name="ATest"><testcase name="a" classname="ATest">
<error message="a() timed out after 300 seconds" type="java.util.concurrent.TimeoutException"/></testcase>
<testcase name="b" classname="ATest"><error message="b() timed out after 5 seconds" type="java.util.concurrent.TimeoutException"/>
</testcase></testsuite>`
	workspace := project(t, map[string]string{"target/surefire-reports/TEST-ATest.xml": report})
	got := outcomes(parse(t, workspace, "", adapter.ProcResult{}))
	want := map[string]outcome{
		"ATest a": {failed, adapter.MessageTimedOut}, // our limit
		"ATest b": {failed, "TimeoutException: b() timed out after 5 seconds"},
		"ATest ":  {passed, ""},
	}
	if !maps.Equal(got, want) {
		t.Errorf("got  %v\nwant %v", got, want)
	}
}

// Surefire has used several names for a @BeforeAll or @AfterAll that failed.
func TestIsClassLevel(t *testing.T) {
	for _, name := range []string{"", "shop.CartTest", "initializationError", "executionError"} {
		if !isClassLevel(name, "shop.CartTest") {
			t.Errorf("%q is taken for a test", name)
		}
	}
	if isClassLevel("total", "shop.CartTest") {
		t.Error("a test is taken for the class")
	}
}

// A class that started and has no report was running when the JVM ended.
func TestParseUnfinishedClasses(t *testing.T) {
	const console = "[INFO] Running shop.CartTest\n[INFO] Tests run: 1\n[INFO] Running shop.HangTest\n"
	files := map[string]string{
		"target/surefire-reports/TEST-shop.CartTest.xml": `<testsuite name="shop.CartTest"><testcase name="a" classname="shop.CartTest"/></testsuite>`,
		"target/surefire-reports/TEST-shop.HangTest.xml": `<testsuite name="shop.HangTest"><testca`, // cut short
		"target/test-classes/shop/CartTest.class":        "",
		"target/test-classes/shop/HangTest.class":        "",
	}
	killed := adapter.ProcResult{ExitCode: -1, TimedOut: true}
	result := parse(t, project(t, files), console, killed)
	want := map[string]outcome{
		"shop.CartTest a": {passed, ""},
		"shop.CartTest ":  {passed, ""},
		"shop.HangTest ":  {failed, adapter.MessageTimedOut},
	}
	if got := outcomes(result); !maps.Equal(got, want) {
		t.Errorf("got  %v\nwant %v", got, want)
	}
	if len(result.Notes) != 1 {
		t.Errorf("Notes = %q, want one that explains the missing test name", result.Notes)
	}

	delete(files, "target/surefire-reports/TEST-shop.HangTest.xml")
	crash := console + "[ERROR] Failed to execute goal org.apache.maven.plugins:maven-surefire-plugin:3.7.0:test (default-test) on project shop: The forked VM terminated\n"
	result = parse(t, project(t, files), crash, adapter.ProcResult{ExitCode: 1})
	want["shop.HangTest "] = outcome{failed, "the test JVM exited while this class was running"}
	if got := outcomes(result); !maps.Equal(got, want) {
		t.Errorf("got  %v\nwant %v", got, want)
	}
}

func TestParseBrokenRuns(t *testing.T) {
	report := map[string]string{"target/surefire-reports/TEST-A.xml": `<testsuite name="A"><testcase name="a" classname="A"/></testsuite>`}
	tests := []struct {
		name    string
		files   map[string]string
		console string
		out     adapter.ProcResult
		want    string
	}{
		// One module was tested and another did not compile.
		{"compile error", report, "[ERROR] COMPILATION ERROR : \n[ERROR] Failed to execute goal org.apache.maven.plugins:maven-compiler-plugin:3.14.1:testCompile (default-testCompile) on project app: Compilation failure\n",
			adapter.ProcResult{ExitCode: 1}, "the code does not compile"},
		{"missing dependency", nil, "[ERROR] Failed to execute goal on project app: Could not resolve dependencies\n", adapter.ProcResult{ExitCode: 1}, "the Maven build failed"},
		{"bad pom.xml", nil, "[ERROR] Some problems were encountered while processing the POMs:\n", adapter.ProcResult{ExitCode: 1}, "the Maven build failed"},
		{"no tests", nil, "[INFO] No tests to run.\n", adapter.ProcResult{}, "Maven found no tests to run"},
		{"stopped while compiling", nil, "[INFO] Compiling\n", adapter.ProcResult{ExitCode: -1, TimedOut: true}, "the time limit was reached before the first test class started"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := parse(t, project(t, tt.files), tt.console, tt.out)
			if !result.Broken || result.BrokenReason != tt.want {
				t.Errorf("Broken = %t, BrokenReason = %q, want %q", result.Broken, result.BrokenReason, tt.want)
			}
			if first, _, _ := strings.Cut(tt.console, "\n"); !strings.Contains(result.BrokenOutput, first) {
				t.Errorf("BrokenOutput = %q, want it to contain %q", result.BrokenOutput, first)
			}
		})
	}
}

// project creates a Maven project with the given files.
func project(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	write(t, filepath.Join(dir, "pom.xml"), "")
	for name, content := range files {
		write(t, filepath.Join(dir, name), content)
	}
	return dir
}

func parse(t *testing.T, workspace, console string, out adapter.ProcResult) adapter.RunResult {
	t.Helper()
	out.StdoutPath = filepath.Join(t.TempDir(), "stdout")
	write(t, out.StdoutPath, console)
	result, err := Adapter{}.Parse(adapter.RunSpec{Workspace: workspace, Timeout: 10 * time.Minute}, out)
	if err != nil {
		t.Fatal(err)
	}
	return result
}
