package java

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/AviK0928/seedflake/internal/adapter"
)

// The files in testdata/gradle are what Gradle and the init script really wrote,
// made by testdata/record-gradle.sh from the project in testdata/src.

func TestParseRecordedGradleEvents(t *testing.T) {
	result := parseGradleRun(t, readFile(t, "outcomes.jsonl"), readFile(t, "outcomes.stderr"), adapter.ProcResult{})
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
		"core:com.example.SameNameTest test":                 {passed, ""},
		"core:com.example.SameNameTest ":                     {passed, ""},
		"legacy:com.example.SameNameTest test":               {failed, "SameNameTest.java:11: only in legacy"},
		"legacy:com.example.SameNameTest ":                   {passed, ""},
		"legacy:com.example.RetriedTest passesTheSecondTime": {failed, "RetriedTest.java:15: attempt 1"},
		"legacy:com.example.RetriedTest ":                    {passed, ""},
		// The JVMs that ran the tests.
		":core:test ":   {passed, ""},
		":legacy:test ": {passed, ""},
	}
	if got := outcomes(result); !maps.Equal(got, want) {
		t.Errorf("got  %v\nwant %v", got, want)
	}
	i := slices.IndexFunc(result.Tests, func(r adapter.TestResult) bool { return r.ID.Name == "fails" })
	if !strings.Contains(result.Tests[i].Output, "com.example.OutcomesTest.fails") {
		t.Errorf("Output = %q, want a stack trace", result.Tests[i].Output)
	}
}

// Gradle calls a test skipped if the JVM ended while it was running.
func TestParseRecordedGradleCrash(t *testing.T) {
	got := outcomes(parseGradleRun(t, readFile(t, "crash.jsonl"), readFile(t, "crash.stderr"), adapter.ProcResult{ExitCode: 1}))
	want := map[string]outcome{
		"crash:com.example.ExitTest exits": {failed, "the test JVM exited during this test"},
		"crash:com.example.ExitTest ":      {passed, ""},
		":crash:test ":                     {passed, ""},
	}
	if !maps.Equal(got, want) {
		t.Errorf("got  %v\nwant %v", got, want)
	}
}

// The JVM ended when no test was running. Gradle 9 words that differently.
func TestParseGradleCrashOutsideTests(t *testing.T) {
	const events = `{"event":"task","task":":test"}
{"event":"start","task":":test","class":"ATest","name":"a()"}
{"event":"finish","task":":test","class":"ATest","name":"a()","result":"SUCCESS"}
`
	tests := []struct{ name, stderr string }{
		{"Gradle 8", `* What went wrong:
Execution failed for task ':test'.
> Process 'Gradle Test Executor 1' finished with non-zero exit value 1
  This problem might be caused by incorrect test process configuration.

* Try:
`},
		{"Gradle 9", `* What went wrong:
Execution failed for task ':test' (registered by plugin 'org.gradle.jvm-test-suite').
> Test process encountered an unexpected problem.
   > Process 'Gradle Test Executor 1' finished with non-zero exit value 1

* Try:
`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := outcomes(parseGradleRun(t, events, tt.stderr, adapter.ProcResult{ExitCode: 1}))
			want := map[string]outcome{
				"ATest a": {passed, ""},
				":test ":  {failed, "the test JVM exited outside any test"},
			}
			if !maps.Equal(got, want) {
				t.Errorf("got  %v\nwant %v", got, want)
			}
		})
	}
}

// A run can be killed while the init script writes a line.
func TestParseGradleEventsCutAnywhere(t *testing.T) {
	events := readFile(t, "outcomes.jsonl")
	for n := 0; n < len(events); n += 29 {
		result := parseGradleRun(t, events[:n], "", adapter.ProcResult{ExitCode: -1, TimedOut: true})
		hung := 0
		for _, r := range result.Tests {
			if r.Message == adapter.MessageTimedOut {
				hung++
			}
		}
		lines := strings.Split(events[:n], "\n")
		want := 0
		if len(lines) > 1 && strings.Contains(lines[len(lines)-2], `"event":"start"`) {
			want = 1 // the last complete line says that a test started
		}
		if hung != want {
			t.Fatalf("after %d bytes: %d tests timed out, want %d", n, hung, want)
		}
	}
}

func TestParseBrokenGradleRuns(t *testing.T) {
	const task = `{"event":"task","task":":core:test"}` + "\n"
	tests := []struct {
		name   string
		events string
		stderr string
		out    adapter.ProcResult
		want   string
	}{
		// One module was tested and another did not compile.
		{"compile error", task, "* What went wrong:\nExecution failed for task ':app:compileTestJava'.\n> Compilation failed; see the compiler output below.\n",
			adapter.ProcResult{ExitCode: 1}, "the code does not compile"},
		{"test JVM cannot start", task, "Execution failed for task ':test'.\n> Test process encountered an unexpected problem.\n   > Could not start Gradle Test Executor 1\n",
			adapter.ProcResult{ExitCode: 1}, "the Gradle build failed"},
		{"another task failed", task, "Execution failed for task ':generate'.\n> no network\n", adapter.ProcResult{ExitCode: 1}, "the Gradle build failed"},
		{"bad build file", "", "* What went wrong:\nA problem occurred evaluating root project 'app'.\n", adapter.ProcResult{ExitCode: 1}, "the Gradle build failed"},
		{"no tests", "", "nothing to do\n", adapter.ProcResult{}, "Gradle found no tests to run"},
		{"stopped while compiling", "", "compiling\n", adapter.ProcResult{ExitCode: -1, TimedOut: true}, "the time limit was reached before the first test started"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := parseGradleRun(t, tt.events, tt.stderr, tt.out)
			if !result.Broken || result.BrokenReason != tt.want {
				t.Errorf("Broken = %t, BrokenReason = %q, want %q", result.Broken, result.BrokenReason, tt.want)
			}
			if !strings.Contains(result.BrokenOutput, tt.stderr) {
				t.Errorf("BrokenOutput = %q, want it to contain %q", result.BrokenOutput, tt.stderr)
			}
		})
	}
}

func TestGradleCommand(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "build.gradle.kts"), "")
	run := adapter.RunSpec{Workspace: dir, ScratchDir: t.TempDir(), Seed: 42, Timeout: 10 * time.Minute}
	command := func() adapter.Command {
		t.Helper()
		got, err := Adapter{}.Command(run)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}

	got := command()
	if got.Path != "gradle" || got.GroupFile != filepath.Join(run.ScratchDir, "groups") {
		t.Errorf("Path = %q, GroupFile = %q", got.Path, got.GroupFile)
	}
	for _, want := range []string{"--no-daemon", "--continue", "--no-build-cache", "test"} {
		if !slices.Contains(got.Args, want) {
			t.Errorf("Args = %q, want %s", got.Args, want)
		}
	}
	run.Target = ":core:test --info"
	write(t, filepath.Join(dir, "gradlew"), "")
	got = command()
	if got.Path != "sh" || got.Args[0] != "./gradlew" || !slices.Equal(got.Args[len(got.Args)-2:], []string{":core:test", "--info"}) {
		t.Errorf("Path = %q, Args = %q", got.Path, got.Args)
	}

	if err := (Adapter{}).Prepare(run); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(filepath.Join(run.ScratchDir, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	var settings gradleSettings
	if err := json.Unmarshal(content, &settings); err != nil {
		t.Fatal(err)
	}
	if seed := settings.Properties["junit.jupiter.execution.order.random.seed"]; seed != "42" {
		t.Errorf("seed = %q, want 42", seed)
	}
}

func TestUsesGradle(t *testing.T) {
	tests := []struct {
		files string
		want  bool
	}{
		{"pom.xml", false},
		{"build.gradle", true},
		{"settings.gradle.kts", true},
		{"pom.xml build.gradle", false},
		{"pom.xml build.gradle gradlew", true},
		{"pom.xml build.gradle gradlew mvnw", false},
	}
	for _, tt := range tests {
		dir := t.TempDir()
		for _, name := range strings.Fields(tt.files) {
			write(t, filepath.Join(dir, name), "")
		}
		if got := usesGradle(dir); got != tt.want {
			t.Errorf("%s: usesGradle = %t, want %t", tt.files, got, tt.want)
		}
		if !(Adapter{}).Detect(dir) {
			t.Errorf("%s: not detected", tt.files)
		}
	}
}

func readFile(t *testing.T, name string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join("testdata/gradle", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

// parseGradleRun runs Parse with the given files. With no events there is no
// file, as when Gradle never got to a test task.
func parseGradleRun(t *testing.T, events, stderr string, out adapter.ProcResult) adapter.RunResult {
	t.Helper()
	dir := t.TempDir()
	run := adapter.RunSpec{Workspace: filepath.Join(dir, "app"), ScratchDir: dir, Timeout: 10 * time.Minute}
	write(t, filepath.Join(run.Workspace, "build.gradle"), "")
	if events != "" {
		write(t, filepath.Join(dir, "events.jsonl"), events)
	}
	out.StdoutPath, out.StderrPath = filepath.Join(dir, "stdout"), filepath.Join(dir, "stderr")
	write(t, out.StdoutPath, "")
	write(t, out.StderrPath, stderr)
	result, err := Adapter{}.Parse(run, out)
	if err != nil {
		t.Fatal(err)
	}
	return result
}
