package java

import (
	"bufio"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/AviK0928/seedflake/internal/adapter"
)

// maxText is the most output kept for explaining why a run is broken.
const maxText = 32 << 10

// mavenCommand returns the command that runs the tests with Maven.
func mavenCommand(run adapter.RunSpec, properties []string) adapter.Command {
	args := []string{
		"--batch-mode",
		"-Dstyle.color=never", // we read this output
		// A module with failing tests must not stop the others. --fail-at-end
		// alone still skips the modules that depend on it.
		"--fail-at-end",
		"-Dmaven.test.failure.ignore=true",
		// Retries hide flaky tests. Failsafe runs integration tests.
		"-Dsurefire.rerunFailingTestsCount=0",
		"-Dfailsafe.rerunFailingTestsCount=0",
		"-Dsurefire.skipAfterFailureCount=0",
		"-Dfailsafe.skipAfterFailureCount=0",
		// By default the order of the files on disk decides, which can differ
		// between two copies. JUnit shuffles from this starting point.
		"-Dsurefire.runOrder=alphabetical",
		"-Dfailsafe.runOrder=alphabetical",
		// The build cache extension would skip tests that passed before.
		"-Dmaven.build.cache.enabled=false",
	}
	for _, property := range properties {
		args = append(args, "-D"+property)
	}
	goals := strings.Fields(run.Target)
	if len(goals) == 0 {
		goals = []string{"test"}
	}
	args = append(args, goals...)

	if isFile(filepath.Join(run.Workspace, "mvnw")) {
		// Through sh, because Git repositories often lack the permission to run
		// the file itself.
		return adapter.Command{Path: "sh", Args: append([]string{"./mvnw"}, args...), Dir: run.Workspace}
	}
	return adapter.Command{Path: "mvn", Args: args, Dir: run.Workspace}
}

// console is what we need from Maven's output.
type console struct {
	started     []string // the test classes that started, in order
	failedGoals []string // the "Failed to execute goal" messages
	errors      limited  // the lines marked as errors
	start       limited  // the beginning of everything
}

var (
	startedLine    = regexp.MustCompile(`^\[INFO\] Running ([\w.$]+)$`)
	failedGoalLine = regexp.MustCompile(`^\[ERROR\] Failed to execute goal (.*)$`)
)

func readConsole(path string) (*console, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	c := &console{}
	reader := bufio.NewReader(f)
	for {
		line, err := reader.ReadString('\n')
		c.start.add(line)
		if strings.HasPrefix(line, "[ERROR]") {
			c.errors.add(line)
		}
		line = strings.TrimSpace(line)
		if m := startedLine.FindStringSubmatch(line); m != nil {
			c.started = append(c.started, m[1])
		}
		if m := failedGoalLine.FindStringSubmatch(line); m != nil {
			c.failedGoals = append(c.failedGoals, m[1])
		}
		if errors.Is(err, io.EOF) {
			return c, nil
		}
		if err != nil {
			return nil, err
		}
	}
}

// brokenReason returns why the build failed for another reason than its tests,
// or "" if it did not. Failing tests alone give exit code 0, because of
// maven.test.failure.ignore. A test JVM that crashes makes the test goal fail,
// and is not a broken build either.
func (c *console) brokenReason(out adapter.ProcResult) string {
	if out.TimedOut || out.ExitCode == 0 {
		return ""
	}
	for _, goal := range c.failedGoals {
		switch {
		case strings.Contains(goal, ":maven-surefire-plugin:"), strings.Contains(goal, ":maven-failsafe-plugin:"):
			continue
		case strings.Contains(goal, "Compilation failure"):
			return "the code does not compile"
		default:
			return "the Maven build failed"
		}
	}
	if len(c.failedGoals) == 0 {
		return "the Maven build failed"
	}
	return ""
}

// text returns the errors, or the beginning of the output if there are none.
func (c *console) text() string {
	if errors := c.errors.String(); errors != "" {
		return errors
	}
	return c.start.String()
}

// limited collects text up to maxText bytes and drops the rest.
type limited struct{ strings.Builder }

func (l *limited) add(s string) {
	l.WriteString(s[:min(len(s), maxText-l.Len())])
}
