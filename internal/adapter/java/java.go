// Package java is the adapter for Java projects. It runs the tests with Maven or
// Gradle.
//
// The two need different ways to get results. Maven leaves a JUnit XML report for
// each test class. Gradle writes its reports only at the very end, so a small
// script of ours writes down what happens during the run.
package java

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/AviK0928/seedflake/internal/adapter"
)

// Adapter runs Java test suites. It keeps no state.
type Adapter struct{}

var _ adapter.Adapter = Adapter{}

// Name returns "java".
func (Adapter) Name() string { return "java" }

// buildFiles are the files that mark the root of a project, for each tool.
var (
	mavenFiles  = []string{"pom.xml"}
	gradleFiles = []string{"settings.gradle", "settings.gradle.kts", "build.gradle", "build.gradle.kts"}
)

// Detect reports whether dir is the root of a Maven or Gradle project.
func (Adapter) Detect(dir string) bool {
	return hasAny(dir, mavenFiles) || hasAny(dir, gradleFiles)
}

// usesGradle chooses the tool for a project. Some have the files of both. The one
// with a wrapper is then the one in use, and otherwise it is Maven.
func usesGradle(dir string) bool {
	if !hasAny(dir, mavenFiles) || !hasAny(dir, gradleFiles) {
		return hasAny(dir, gradleFiles)
	}
	return isFile(filepath.Join(dir, "gradlew")) && !isFile(filepath.Join(dir, "mvnw"))
}

// Prepare gets the workspace ready for one run.
func (Adapter) Prepare(run adapter.RunSpec) error {
	if usesGradle(run.Workspace) {
		return prepareGradle(run)
	}
	return prepareMaven(run)
}

// Command returns the command for one run. The target is one or more Maven goals
// or Gradle tasks, and can contain options, such as "verify -pl core".
func (Adapter) Command(run adapter.RunSpec) (adapter.Command, error) {
	if usesGradle(run.Workspace) {
		return gradleCommand(run), nil
	}
	return mavenCommand(run)
}

// Parse reads the results of one run.
func (Adapter) Parse(run adapter.RunSpec, out adapter.ProcResult) (adapter.RunResult, error) {
	parse := parseMaven
	if usesGradle(run.Workspace) {
		parse = parseGradle
	}
	collected, err := parse(run, out)
	if err != nil || collected.broken.Broken {
		return collected.broken, err
	}
	notes, err := orderNotes(run.Workspace, collected.jupiter)
	if err != nil {
		return adapter.RunResult{}, fmt.Errorf("look for tests that cannot be shuffled: %w", err)
	}
	if hasAny(run.Workspace, mavenFiles) && hasAny(run.Workspace, gradleFiles) {
		used := "Maven"
		if usesGradle(run.Workspace) {
			used = "Gradle"
		}
		notes = append(notes, "This project can be built with Maven and with Gradle. "+used+" was used.")
	}
	return adapter.RunResult{Tests: collected.tests, Notes: append(collected.notes, notes...)}, nil
}

// WriteLog writes what Maven or Gradle printed.
func (Adapter) WriteLog(w io.Writer, run adapter.RunSpec, out adapter.ProcResult) error {
	for _, path := range []string{out.StdoutPath, out.StderrPath} {
		if err := adapter.CopyLog(w, path, run); err != nil {
			return fmt.Errorf("copy build output: %w", err)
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
// They are system properties of the JVM that runs the tests, where JUnit looks
// for them.
func junitProperties(run adapter.RunSpec) (map[string]string, error) {
	config, err := readJUnitConfig(run.Workspace)
	if err != nil {
		return nil, fmt.Errorf("read JUnit settings: %w", err)
	}
	properties := map[string]string{
		"junit.jupiter.testmethod.order.default":    "org.junit.jupiter.api.MethodOrderer$Random",
		"junit.jupiter.testclass.order.default":     "org.junit.jupiter.api.ClassOrderer$Random",
		"junit.jupiter.execution.order.random.seed": strconv.FormatInt(run.Seed, 10),
	}
	if !config.ownTimeout {
		properties["junit.jupiter.execution.timeout.default"] = fmt.Sprintf("%ds", int(testLimit(run.Timeout).Seconds()))
	}
	return properties, nil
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

// isBuildOutput reports whether dir is the output folder of Maven or Gradle. A
// source folder can have the same name, so look for the build file beside it.
func isBuildOutput(dir string) bool {
	return isMavenOutput(dir) || filepath.Base(dir) == "build" && hasAny(filepath.Dir(dir), gradleFiles)
}

func isMavenOutput(dir string) bool {
	return filepath.Base(dir) == "target" && hasAny(filepath.Dir(dir), mavenFiles)
}

// hasAny reports whether dir contains one of the files.
func hasAny(dir string, names []string) bool {
	return slices.ContainsFunc(names, func(name string) bool { return isFile(filepath.Join(dir, name)) })
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}
