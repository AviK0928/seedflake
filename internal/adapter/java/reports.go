package java

import (
	"cmp"
	"encoding/xml"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/AviK0928/seedflake/internal/adapter"
)

const (
	messageCrashed = "the test JVM exited while this class was running"

	maxMessage = 200 // runes
)

// reportFile is one JUnit XML report. There is one for each test class.
type reportFile struct {
	path   string
	module string // the module's folder in the project, or "" for the root
}

// findReports returns the reports of every module.
func findReports(workspace string) ([]reportFile, error) {
	var reports []reportFile
	err := filepath.WalkDir(workspace, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() || !isMavenOutput(path) {
			return nil
		}
		module, err := filepath.Rel(workspace, filepath.Dir(path))
		if err != nil {
			return err
		}
		if module == "." {
			module = ""
		}
		found, err := reportsIn(path)
		for _, report := range found {
			reports = append(reports, reportFile{path: report, module: module})
		}
		return cmp.Or(err, filepath.SkipDir)
	})
	return reports, err
}

// reportsIn returns the reports below a module's output folder. Projects can
// choose the folder's name, so go by the names of the files.
func reportsIn(output string) ([]string, error) {
	var paths []string
	err := filepath.WalkDir(output, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := entry.Name()
		if entry.IsDir() && (name == "classes" || name == "test-classes") {
			return filepath.SkipDir // copies of the project's own files
		}
		if !entry.IsDir() && strings.HasPrefix(name, "TEST-") && strings.HasSuffix(name, ".xml") {
			paths = append(paths, path)
		}
		return nil
	})
	return paths, err
}

// suite is the content of a report. The names of the XML elements are the ones
// that Ant once used, and most tools still write them.
type suite struct {
	Name       string `xml:"name,attr"`
	Properties []struct {
		Name  string `xml:"name,attr"`
		Value string `xml:"value,attr"`
	} `xml:"properties>property"`
	Cases []testCase `xml:"testcase"`
}

type testCase struct {
	Name  string `xml:"name,attr"`
	Class string `xml:"classname,attr"`
	Time  string `xml:"time,attr"`

	Failures []problem `xml:"failure"` // an assertion failed
	Errors   []problem `xml:"error"`   // another exception

	// With retries, Surefire marks a test that failed first and passed later as
	// flaky, and calls the test itself passed. To us that is a failure.
	FlakyFailures []problem `xml:"flakyFailure"`
	FlakyErrors   []problem `xml:"flakyError"`

	Skipped *struct{} `xml:"skipped"`
	Stdout  string    `xml:"system-out"`
	Stderr  string    `xml:"system-err"`
}

type problem struct {
	Message string `xml:"message,attr"`
	Type    string `xml:"type,attr"`
	Text    string `xml:",chardata"`
	Stack   string `xml:"stackTrace"` // where flaky entries keep the text
}

func readSuite(path string) (suite, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return suite{}, err
	}
	var s suite
	err = xml.Unmarshal(content, &s)
	return s, err
}

// results collects the results of one run.
type results struct {
	limit    time.Duration // the time limit we gave to each test
	tests    []adapter.TestResult
	index    map[adapter.TestID]int
	finished map[string]bool // classes with a report, with their module
	jupiter  string          // the version of JUnit 5 or 6, if it is known
	notes    []string

	broken adapter.RunResult // set in place of all the others if the run is broken
}

func newResults(limit time.Duration) *results {
	return &results{limit: limit, index: map[adapter.TestID]int{}, finished: map[string]bool{}}
}

// brokenRun returns the results of a run that has none.
func brokenRun(reason, output string) *results {
	return &results{broken: adapter.RunResult{Broken: true, BrokenReason: reason, BrokenOutput: output}}
}

// suiteName returns the TestID.Suite for a class. Two modules can have a class
// with the same name, so the module is part of it.
func suiteName(module, class string) string {
	if module == "" {
		return class
	}
	return module + ":" + class
}

var jupiterJar = regexp.MustCompile(`junit-jupiter-engine-(\d+\.\d+[\w.-]*)\.jar`)

// addSuite adds the results in one report.
func (r *results) addSuite(module string, s suite) {
	r.finished[suiteName(module, s.Name)] = true
	r.add(adapter.TestResult{ID: adapter.TestID{Suite: suiteName(module, s.Name)}, Status: adapter.StatusPassed})
	for _, c := range s.Cases {
		class := cmp.Or(c.Class, s.Name)
		id := adapter.TestID{Suite: suiteName(module, class)}
		// The code around the tests always gets a result, so that a @BeforeAll
		// that fails only sometimes is seen as flaky.
		r.add(adapter.TestResult{ID: id, Status: adapter.StatusPassed})
		if !isClassLevel(c.Name, class) {
			id.Name = c.Name
		}
		r.add(r.testResult(id, class, c))
	}
	for _, p := range s.Properties {
		if m := jupiterJar.FindStringSubmatch(p.Value); m != nil {
			r.jupiter = m[1]
		}
	}
}

// isClassLevel reports whether an entry stands for a class's @BeforeAll,
// @AfterAll or constructor, and not for a test. Older Surefire versions use the
// class's name for it.
func isClassLevel(name, class string) bool {
	return name == "" || name == class || name == "initializationError" || name == "executionError"
}

func (r *results) testResult(id adapter.TestID, class string, c testCase) adapter.TestResult {
	seconds, _ := strconv.ParseFloat(strings.ReplaceAll(c.Time, ",", ""), 64)
	duration := time.Duration(seconds * float64(time.Second))
	for _, problems := range [][]problem{c.Failures, c.Errors, c.FlakyFailures, c.FlakyErrors} {
		if len(problems) > 0 {
			return r.failure(id, class, duration, problems[0], c.Stdout, c.Stderr)
		}
	}
	status := adapter.StatusPassed
	if c.Skipped != nil {
		status = adapter.StatusSkipped
	}
	return adapter.TestResult{ID: id, Status: status, Duration: duration}
}

// failure returns the result of a test that failed because of p.
func (r *results) failure(id adapter.TestID, class string, duration time.Duration, p problem, printed ...string) adapter.TestResult {
	message := p.message(class)
	if p.isTimeout(r.limit) {
		message = adapter.MessageTimedOut
	}
	output := p.Text + p.Stack
	for _, text := range printed {
		if text = strings.TrimSpace(text); text != "" {
			output += "\n--- the test printed ---\n" + text
		}
	}
	return adapter.TestResult{
		ID:       id,
		Status:   adapter.StatusFailed,
		Duration: duration,
		Message:  message,
		Output:   output[:min(len(output), maxText)],
	}
}

// add stores a result. If there are several for one ID, a failure wins over a
// pass, and a pass over a skip.
func (r *results) add(result adapter.TestResult) {
	i, exists := r.index[result.ID]
	if !exists {
		r.index[result.ID] = len(r.tests)
		r.tests = append(r.tests, result)
		return
	}
	rank := map[adapter.Status]int{adapter.StatusSkipped: 0, adapter.StatusPassed: 1, adapter.StatusFailed: 2}
	if rank[result.Status] > rank[r.tests[i].Status] {
		r.tests[i] = result
	}
}

// addUnfinished adds a failure for each class that started but has no report.
// A report is written when its class is done, so the tests that finished in such
// a class are lost, and nothing says which test was running.
func (r *results) addUnfinished(workspace string, started []string, killed bool) error {
	message := messageCrashed
	if killed {
		message = adapter.MessageTimedOut
	}
	any := false
	for _, class := range started {
		modules, err := modulesWith(workspace, class)
		if err != nil {
			return err
		}
		for _, module := range modules {
			name := suiteName(module, class)
			if r.finished[name] {
				continue
			}
			any = true
			r.add(adapter.TestResult{ID: adapter.TestID{Suite: name}, Status: adapter.StatusFailed, Message: message})
			break // each line stands for one class
		}
	}
	if any {
		r.notes = append(r.notes, "Some classes stopped before they were done. Java's reports are written one class at a time, "+
			"so seedflake knows the class but not the test, and the class's other results in that run are lost.")
	}
	return nil
}

// modulesWith returns the modules that have a compiled test class.
func modulesWith(workspace, class string) ([]string, error) {
	file := strings.ReplaceAll(class, ".", "/") + ".class"
	var modules []string
	err := filepath.WalkDir(workspace, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() || !isMavenOutput(path) {
			return nil
		}
		if isFile(filepath.Join(path, "test-classes", file)) {
			module, err := filepath.Rel(workspace, filepath.Dir(path))
			if err != nil {
				return err
			}
			if module == "." {
				module = ""
			}
			modules = append(modules, module)
		}
		return filepath.SkipDir
	})
	return modules, err
}

// message returns the failure's reason on one line, with its place in the test
// class.
func (p problem) message(class string) string {
	reason := strings.Join(strings.Fields(p.Message), " ")
	kind := p.Type[strings.LastIndexAny(p.Type, ".$")+1:]
	switch {
	case reason == "":
		reason = cmp.Or(kind, "failed without a message")
	case !strings.HasPrefix(kind, "Assertion") && kind != "" && kind != "ComparisonFailure":
		reason = kind + ": " + reason
	}
	if place := placeIn(class, p.Text+p.Stack); place != "" {
		reason = place + ": " + reason
	}
	if runes := []rune(reason); len(runes) > maxMessage {
		reason = string(runes[:maxMessage])
	}
	return reason
}

// isTimeout reports whether JUnit stopped the test at the limit we gave it, and
// not at one that the project set.
func (p problem) isTimeout(limit time.Duration) bool {
	unit := "seconds"
	if limit == time.Second {
		unit = "second"
	}
	return p.Type == "java.util.concurrent.TimeoutException" &&
		strings.HasSuffix(p.Message, fmt.Sprintf(" timed out after %d %s", int(limit.Seconds()), unit))
}

var stackFrame = regexp.MustCompile(`(?m)^\s*at (?:[^\s/(]*/)*([\w.$]+)\(([^():]+:\d+)\)`)

// placeIn returns the first line of the class in a stack trace, such as
// UsersTest.java:42.
func placeIn(class, trace string) string {
	outer, _, _ := strings.Cut(class, "$")
	for _, frame := range stackFrame.FindAllStringSubmatch(trace, -1) {
		if rest, ok := strings.CutPrefix(frame[1], outer); ok && strings.IndexAny(rest, ".$") == 0 {
			return frame[2]
		}
	}
	return ""
}
