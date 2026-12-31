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

const mavenExample = "../../examples/java-maven-flaky"

// warmMaven runs the example once, without a time limit. The first use of Maven
// downloads its plugins, and that must not count as part of a test's time.
var warmMaven = sync.OnceValue(func() error {
	dir, err := os.MkdirTemp("", "warm-maven-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	if err := os.CopyFS(dir, os.DirFS(mavenExample)); err != nil {
		return err
	}
	command := exec.Command("mvn", "--batch-mode", "--quiet", "-Dmaven.test.failure.ignore=true", "test")
	command.Dir = dir
	if out, err := command.CombinedOutput(); err != nil {
		return fmt.Errorf("%w\n%s", err, out)
	}
	return nil
})

func needMaven(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("mvn"); err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal(err) // in CI a skipped test would go unnoticed
		}
		t.Skip("Maven is not installed")
	}
	if err := warmMaven(); err != nil {
		t.Fatalf("run the example with Maven: %v", err)
	}
}

// mavenProject creates a project with the example's pom.xml and one test class
// for each name in classes.
func mavenProject(t *testing.T, classes map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	pom, err := os.ReadFile(filepath.Join(mavenExample, "pom.xml"))
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "pom.xml"), string(pom))
	folder := filepath.Join(dir, "src/test/java")
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range classes {
		writeFile(t, filepath.Join(folder, name+".java"), "import org.junit.jupiter.api.Test;\n\nclass "+name+" {\n"+body+"}\n")
	}
	return dir
}

func TestRunFindsFlakyJavaTests(t *testing.T) {
	needMaven(t)
	out := t.TempDir()
	// Seed 106 is the first one that puts register before registryStartsEmpty.
	code, stdout, _ := runProgram(t, "run", mavenExample, "--seed", "104", "--runs", "4", "--out", out)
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
	if _, err := os.Stat(filepath.Join(mavenExample, "target")); err == nil {
		t.Error("Maven wrote to the user's project")
	}
}

// A test that waits can be interrupted, so JUnit stops it and names it.
func TestRunNamesAJavaTestThatHangs(t *testing.T) {
	needMaven(t)
	t.Parallel()
	project := mavenProject(t, map[string]string{"WaitTest": `
    @Test
    void waits() throws Exception {
        new java.util.concurrent.CountDownLatch(1).await();
    }

    @Test
    void passes() {
    }
`})
	code, stdout, _ := runProgram(t, "run", project, "--runs", "1", "--timeout", "40s")
	if code != exitFailing {
		t.Errorf("exit code = %d, want %d", code, exitFailing)
	}
	checkOutput(t, "stdout", stdout, "0 flaky, 1 failing, 1 stable, 0 skipped\n")
	checkOutput(t, "stdout", stdout, "  WaitTest waits\n      1x  timed out\n")
}

// A test in an endless loop cannot be interrupted. The whole run is killed, and
// only the class is known. The test's child process must not survive.
func TestRunKillsAJavaTestThatCannotBeInterrupted(t *testing.T) {
	needMaven(t)
	t.Parallel()
	pidFile := filepath.Join(t.TempDir(), "child")
	project := mavenProject(t, map[string]string{"LoopTest": fmt.Sprintf(`
    @Test
    void loops() throws Exception {
        Process child = new ProcessBuilder("sleep", "300").start();
        java.nio.file.Files.writeString(java.nio.file.Path.of(%q), "" + child.pid());
        while (true) {
            Thread.onSpinWait();
        }
    }
`, pidFile)})
	code, stdout, _ := runProgram(t, "run", project, "--runs", "1", "--timeout", "20s")
	if code != exitFailing {
		t.Errorf("exit code = %d, want %d", code, exitFailing)
	}
	checkOutput(t, "stdout", stdout, "  LoopTest (no single test to blame)\n      1x  timed out\n")
	checkOutput(t, "stdout", stdout, "seedflake knows the class but not the test")
	checkProcessEnded(t, pidFile)
}

func TestRunReportsAJavaClassThatEndsTheJVM(t *testing.T) {
	needMaven(t)
	t.Parallel()
	project := mavenProject(t, map[string]string{"ExitTest": `
    @Test
    void exits() {
        System.exit(1);
    }
`})
	code, stdout, _ := runProgram(t, "run", project, "--runs", "1")
	if code != exitFailing {
		t.Errorf("exit code = %d, want %d", code, exitFailing)
	}
	checkOutput(t, "stdout", stdout, "  ExitTest (no single test to blame)\n      1x  the test JVM exited while this class was running\n")
}

func TestRunStopsWhenJavaDoesNotCompile(t *testing.T) {
	needMaven(t)
	t.Parallel()
	project := mavenProject(t, map[string]string{"BadTest": "    int x = \"ten\";\n"})
	code, stdout, stderr := runProgram(t, "run", project, "--runs", "5")
	if code != exitCannotRun {
		t.Errorf("exit code = %d, want %d", code, exitCannotRun)
	}
	checkOutput(t, "stdout", stdout, "The reason: the code does not compile\n")
	checkOutput(t, "stdout", stdout, filepath.Join(project, "src/test/java/BadTest.java"))
	if strings.Contains(stderr, "2/5 runs") {
		t.Error("the broken build was repeated")
	}
}
