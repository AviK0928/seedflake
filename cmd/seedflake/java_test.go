package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// buildTool is a tool that runs Java tests.
type buildTool struct {
	name    string
	example string   // a project that uses it
	files   []string // the example's build files
	warm    func() error
}

var (
	maven = buildTool{
		name:    "mvn",
		example: "../../examples/java-maven-flaky",
		files:   []string{"pom.xml"},
		warm:    warmUp("../../examples/java-maven-flaky", "mvn", "--batch-mode", "-Dmaven.test.failure.ignore=true", "test"),
	}
	gradle = buildTool{
		name:    "gradle",
		example: "../../examples/java-gradle-flaky",
		files:   []string{"settings.gradle", "build.gradle"},
		warm:    warmUp("../../examples/java-gradle-flaky", "gradle", "--no-daemon", "test", "--tests", "*UsersTest.isAdult*"),
	}
)

// warmUp returns a function that runs a command once in a copy of the example. The
// first use of a tool downloads what it needs, and that must not count as part of
// a test's time.
func warmUp(example, name string, args ...string) func() error {
	return sync.OnceValue(func() error {
		dir, err := os.MkdirTemp("", "warm-up-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(dir)
		if err := os.CopyFS(dir, os.DirFS(example)); err != nil {
			return err
		}
		command := exec.Command(name, args...)
		command.Dir = dir
		if out, err := command.CombinedOutput(); err != nil {
			return fmt.Errorf("%w\n%s", err, out)
		}
		return nil
	})
}

func (b buildTool) need(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath(b.name); err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal(err) // in CI a skipped test would go unnoticed
		}
		t.Skip(b.name + " is not installed")
	}
	if err := b.warm(); err != nil {
		t.Fatalf("run the example with %s: %v", b.name, err)
	}
}

// project creates a project with the example's build files and one test class.
func (b buildTool) project(t *testing.T, class, body string) string {
	t.Helper()
	dir := t.TempDir()
	for _, name := range b.files {
		content, err := os.ReadFile(filepath.Join(b.example, name))
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(dir, name), string(content))
	}
	folder := filepath.Join(dir, "src/test/java")
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(folder, class+".java"), "import org.junit.jupiter.api.Test;\n\nclass "+class+" {\n"+body+"}\n")
	return dir
}

// Both tools must give the same result for the same tests.
func TestRunFindsFlakyJavaTests(t *testing.T) {
	for _, tool := range []buildTool{maven, gradle} {
		t.Run(tool.name, func(t *testing.T) {
			tool.need(t)
			// Seed 106 is the first one that puts register before registryStartsEmpty.
			code, stdout, _ := runProgram(t, "run", tool.example, "--seed", "104", "--runs", "4", "--out", t.TempDir())
			if code != exitFlaky {
				t.Errorf("exit code = %d, want %d", code, exitFlaky)
			}
			for _, want := range []string{
				"2 flaky, 1 failing, 4 stable, 1 skipped\n",
				"  com.example.users.UsersTest registryStartsEmpty\n",
				"UsersTest.java:37: expected: <0> but was: <1>\n",
				"  com.example.users.UsersTest sometimesSlow\n    failed 1 of 4 runs: 25%,",
				"Failing every time\n  com.example.users.UsersTest alwaysFails\n",
			} {
				checkOutput(t, "stdout", stdout, want)
			}
			for _, output := range []string{"target", "build", ".gradle"} {
				if _, err := os.Stat(filepath.Join(tool.example, output)); err == nil {
					t.Errorf("%s wrote %s to the user's project", tool.name, output)
				}
			}
		})
	}
}

// A test in an endless loop cannot be interrupted, so the whole run is killed.
// Nothing may survive: not the test's child process, and not Gradle's daemon,
// which is in a process group of its own.
func TestRunKillsAJavaTestThatLoops(t *testing.T) {
	tests := []struct {
		tool buildTool
		want string
	}{
		{maven, "  LoopTest (no single test to blame)\n      1x  timed out\n"}, // it reports class by class
		{gradle, "  LoopTest loops\n      1x  timed out\n"},
	}
	for _, tt := range tests {
		t.Run(tt.tool.name, func(t *testing.T) {
			tt.tool.need(t)
			dir := t.TempDir()
			child, jvm, parent := filepath.Join(dir, "child"), filepath.Join(dir, "jvm"), filepath.Join(dir, "parent")
			project := tt.tool.project(t, "LoopTest", fmt.Sprintf(`
    private static void write(String file, ProcessHandle process) throws Exception {
        java.nio.file.Files.writeString(java.nio.file.Path.of(file), "" + process.pid());
    }

    @Test
    void loops() throws Exception {
        write(%q, new ProcessBuilder("sleep", "300").start().toHandle());
        write(%q, ProcessHandle.current());
        write(%q, ProcessHandle.current().parent().get());
        while (true) {
            Thread.onSpinWait();
        }
    }
`, child, jvm, parent))
			code, stdout, _ := runProgram(t, "run", project, "--runs", "1", "--timeout", "30s")
			if code != exitFailing {
				t.Errorf("exit code = %d, want %d", code, exitFailing)
			}
			checkOutput(t, "stdout", stdout, tt.want)
			for _, pidFile := range []string{child, jvm, parent} {
				checkProcessEnded(t, pidFile)
			}
		})
	}
}

// Gradle skips a test task when nothing changed since it last passed, so five
// runs in one folder could really be one. The test counts for itself.
func TestRunRunsGradleTestsEveryTime(t *testing.T) {
	gradle.need(t)
	t.Parallel()
	counter := filepath.Join(t.TempDir(), "counter")
	project := gradle.project(t, "CountTest", fmt.Sprintf(`
    @Test
    void counts() throws Exception {
        java.nio.file.Files.writeString(java.nio.file.Path.of(%q), ProcessHandle.current().pid() + "\n",
                java.nio.file.StandardOpenOption.CREATE, java.nio.file.StandardOpenOption.APPEND);
    }
`, counter))
	// One worker, so that every run uses the same copy.
	code, stdout, _ := runProgram(t, "run", project, "--runs", "5", "--workers", "1")
	if code != exitClean {
		t.Errorf("exit code = %d, want %d\n%s", code, exitClean, stdout)
	}
	content, err := os.ReadFile(counter)
	if err != nil {
		t.Fatal(err)
	}
	jvms := map[string]bool{}
	for _, pid := range strings.Fields(string(content)) {
		jvms[pid] = true
	}
	if len(jvms) != 5 {
		t.Errorf("5 runs used %d test JVMs: %q", len(jvms), content)
	}
}

// A test that waits can be interrupted, so JUnit stops it and names it.
func TestRunNamesAJavaTestThatWaits(t *testing.T) {
	maven.need(t)
	t.Parallel()
	project := maven.project(t, "WaitTest", `
    @Test
    void waits() throws Exception {
        new java.util.concurrent.CountDownLatch(1).await();
    }

    @Test
    void passes() {
    }
`)
	code, stdout, _ := runProgram(t, "run", project, "--runs", "1", "--timeout", "40s")
	if code != exitFailing {
		t.Errorf("exit code = %d, want %d", code, exitFailing)
	}
	checkOutput(t, "stdout", stdout, "0 flaky, 1 failing, 1 stable, 0 skipped\n")
	checkOutput(t, "stdout", stdout, "  WaitTest waits\n      1x  timed out\n")
}

func TestRunReportsAJavaTestThatEndsTheJVM(t *testing.T) {
	tests := []struct {
		tool buildTool
		want string
	}{
		{maven, "  ExitTest (no single test to blame)\n      1x  the test JVM exited while this class was running\n"},
		{gradle, "  ExitTest exits\n      1x  the test JVM exited during this test\n"},
	}
	for _, tt := range tests {
		t.Run(tt.tool.name, func(t *testing.T) {
			tt.tool.need(t)
			t.Parallel()
			project := tt.tool.project(t, "ExitTest", `
    @Test
    void exits() {
        System.exit(1);
    }
`)
			code, stdout, _ := runProgram(t, "run", project, "--runs", "1")
			if code != exitFailing {
				t.Errorf("exit code = %d, want %d", code, exitFailing)
			}
			checkOutput(t, "stdout", stdout, tt.want)
		})
	}
}

func TestRunStopsWhenJavaDoesNotCompile(t *testing.T) {
	for _, tool := range []buildTool{maven, gradle} {
		t.Run(tool.name, func(t *testing.T) {
			tool.need(t)
			t.Parallel()
			project := tool.project(t, "BadTest", "    int x = \"ten\";\n")
			code, stdout, stderr := runProgram(t, "run", project, "--runs", "5")
			if code != exitCannotRun {
				t.Errorf("exit code = %d, want %d", code, exitCannotRun)
			}
			checkOutput(t, "stdout", stdout, "The reason: the code does not compile\n")
			checkOutput(t, "stdout", stdout, filepath.Join(project, "src/test/java/BadTest.java"))
			if strings.Contains(stderr, "2/5 runs") {
				t.Error("the broken build was repeated")
			}
		})
	}
}
