// Package java is the adapter for Java projects. It runs the tests with Maven
// and reads the JUnit XML reports that they leave.
package java

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/AviK0928/seedflake/internal/adapter"
)

// Adapter runs Java test suites. It keeps no state.
type Adapter struct{}

var _ adapter.Adapter = Adapter{}

// Name returns "java".
func (Adapter) Name() string { return "java" }

// Detect reports whether dir is the root of a Maven project.
func (Adapter) Detect(dir string) bool { return isFile(filepath.Join(dir, "pom.xml")) }

// Prepare removes the reports of the last run. If they stayed, a run that
// crashed would look like the one before it.
func (Adapter) Prepare(run adapter.RunSpec) error {
	reports, err := findReports(run.Workspace)
	if err != nil {
		return fmt.Errorf("find old test reports: %w", err)
	}
	for _, r := range reports {
		if err := os.Remove(r.path); err != nil {
			return fmt.Errorf("remove old test report: %w", err)
		}
	}
	return nil
}

// Command returns the Maven command for one run. The target is one or more
// Maven goals or options, such as "verify" or "test -pl core".
func (Adapter) Command(run adapter.RunSpec) (adapter.Command, error) {
	config, err := readJUnitConfig(run.Workspace)
	if err != nil {
		return adapter.Command{}, fmt.Errorf("read JUnit settings: %w", err)
	}
	return mavenCommand(run, junitProperties(run, config)), nil
}

// Parse reads the reports of one run.
func (Adapter) Parse(run adapter.RunSpec, out adapter.ProcResult) (adapter.RunResult, error) {
	console, err := readConsole(out.StdoutPath)
	if err != nil {
		return adapter.RunResult{}, fmt.Errorf("read Maven output: %w", err)
	}
	if reason := console.brokenReason(out); reason != "" {
		return adapter.RunResult{Broken: true, BrokenReason: reason, BrokenOutput: console.errors.String()}, nil
	}

	files, err := findReports(run.Workspace)
	if err != nil {
		return adapter.RunResult{}, fmt.Errorf("find test reports: %w", err)
	}
	collected := newResults(testLimit(run.Timeout))
	for _, file := range files {
		suite, err := readSuite(file.path)
		if err != nil && out.TimedOut {
			continue // half written when the run was killed
		}
		if err != nil {
			return adapter.RunResult{}, fmt.Errorf("read test report %s: %w", filepath.Base(file.path), err)
		}
		collected.addSuite(file.module, suite)
	}
	if err := collected.addUnfinished(run.Workspace, console.started, out.TimedOut); err != nil {
		return adapter.RunResult{}, fmt.Errorf("find unfinished classes: %w", err)
	}

	if len(collected.tests) == 0 {
		reason := "Maven found no tests to run"
		if out.TimedOut {
			reason = "the time limit was reached before the first test class started"
		}
		return adapter.RunResult{Broken: true, BrokenReason: reason, BrokenOutput: console.text()}, nil
	}
	notes, err := orderNotes(run.Workspace, collected.jupiter)
	if err != nil {
		return adapter.RunResult{}, fmt.Errorf("look for tests that cannot be shuffled: %w", err)
	}
	return adapter.RunResult{Tests: collected.tests, Notes: append(collected.notes, notes...)}, nil
}

// WriteLog writes what Maven printed.
func (Adapter) WriteLog(w io.Writer, run adapter.RunSpec, out adapter.ProcResult) error {
	for _, path := range []string{out.StdoutPath, out.StderrPath} {
		if err := adapter.CopyLog(w, path, run); err != nil {
			return fmt.Errorf("copy Maven output: %w", err)
		}
	}
	return nil
}

// testLimit returns the time limit to give each single test. JUnit then stops a
// test that hangs and says which one it was, and the other tests can still run.
// It is half the limit for the whole run, because compiling, the tests before it
// and the ones after it take time too.
func testLimit(run time.Duration) time.Duration {
	return max(run/2, time.Second).Truncate(time.Second)
}

// junitProperties returns the settings that make JUnit 5 and 6 shuffle by seed.
// Maven passes them on to the JVM that runs the tests, where JUnit looks for
// them.
func junitProperties(run adapter.RunSpec, config junitConfig) []string {
	properties := []string{
		"junit.jupiter.testmethod.order.default=org.junit.jupiter.api.MethodOrderer$Random",
		"junit.jupiter.testclass.order.default=org.junit.jupiter.api.ClassOrderer$Random",
		fmt.Sprintf("junit.jupiter.execution.order.random.seed=%d", run.Seed),
	}
	if !config.ownTimeout {
		properties = append(properties, fmt.Sprintf("junit.jupiter.execution.timeout.default=%ds", int(testLimit(run.Timeout).Seconds())))
	}
	return properties
}

// junitConfig is what matters to us in the project's own JUnit settings.
type junitConfig struct {
	ownTimeout bool // the project sets a time limit for its tests, so keep that
	parallel   bool
}

var (
	ownTimeout = regexp.MustCompile(`(?m)^\s*junit\.jupiter\.execution\.timeout\.default\s*[=:]`)
	parallel   = regexp.MustCompile(`(?m)^\s*junit\.jupiter\.execution\.parallel\.enabled\s*[=:]\s*true`)
)

func readJUnitConfig(workspace string) (junitConfig, error) {
	var config junitConfig
	err := walkProject(workspace, func(path string) error {
		if filepath.Base(path) != "junit-platform.properties" {
			return nil
		}
		content, err := os.ReadFile(path)
		config.ownTimeout = config.ownTimeout || ownTimeout.Match(content)
		config.parallel = config.parallel || parallel.Match(content)
		return err
	})
	return config, err
}

// Test frameworks that have no order that follows a seed.
var unordered = []struct {
	name string
	used *regexp.Regexp
}{
	// Not org.junit.Assert, which JUnit 5 tests use as well.
	{"JUnit 4", regexp.MustCompile(`(?m)^\s*import\s+(org\.junit\.(Test|\*|runner\.\w+)|junit\.framework\.(TestCase|\*))\b`)},
	{"TestNG", regexp.MustCompile(`(?m)^\s*import\s+org\.testng\.annotations\.`)},
}

// orderNotes returns a note for each reason why some tests were not shuffled.
// jupiter is the project's version of JUnit 5 or 6, or "" if it is not known.
func orderNotes(workspace, jupiter string) ([]string, error) {
	files := make([][]string, len(unordered))
	err := walkProject(workspace, func(path string) error {
		if !slices.Contains([]string{".java", ".kt", ".groovy", ".scala"}, filepath.Ext(path)) {
			return nil
		}
		content, err := os.ReadFile(path)
		for i, framework := range unordered {
			if framework.used.Match(content) {
				files[i] = append(files[i], filepath.Base(path))
			}
		}
		return err
	})
	if err != nil {
		return nil, err
	}

	var notes []string
	for i, framework := range unordered {
		if n := len(files[i]); n > 0 {
			notes = append(notes, fmt.Sprintf("The %[1]s tests were not shuffled, because %[1]s has no order that follows a seed. "+
				"Tests that depend on the order are not found there. Files that use it: %[2]d, such as %[3]s.", framework.name, n, files[i][0]))
		}
	}
	var major, minor int
	if n, _ := fmt.Sscanf(jupiter, "%d.%d", &major, &minor); n == 2 && major == 5 && minor < 7 {
		notes = append(notes, "The tests were not shuffled. That needs JUnit 5.7 or newer, and this project has "+jupiter+".")
	}
	config, err := readJUnitConfig(workspace)
	if config.parallel {
		notes = append(notes, "This project lets JUnit run tests in parallel, so the same seed may not give the same order again.")
	}
	return notes, err
}

// walkProject calls visit for every file in the project, without build output
// and hidden folders.
func walkProject(workspace string, visit func(path string) error) error {
	return filepath.WalkDir(workspace, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() {
			return visit(path)
		}
		if path != workspace && (strings.HasPrefix(entry.Name(), ".") || entry.Name() == "node_modules" || isBuildOutput(path)) {
			return filepath.SkipDir
		}
		return nil
	})
}

// isBuildOutput reports whether dir is Maven's output folder. A source folder
// can have the same name, so look for the build file beside it.
func isBuildOutput(dir string) bool {
	return filepath.Base(dir) == "target" && isFile(filepath.Join(filepath.Dir(dir), "pom.xml"))
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}
