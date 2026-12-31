package golang

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/AviK0928/seedflake/internal/adapter"
)

// Messages for failures where Go itself gives no reason.
const (
	messageNoReason = "failed without a message"
	messageCrashed  = "the test process exited during this test"
	messageOutside  = "failed outside any test"
)

// maxText is the most output kept in memory for one test, one package or one
// build. The rest is dropped, so a noisy test cannot use up the memory.
const maxText = 32 << 10

// maxMessage is about how long a failure message made of several lines may get.
const maxMessage = 200

// event is one line of "go test -json" output. "go doc test2json" describes the
// test events and "go help buildjson" the build events, which have ImportPath
// instead of Package.
type event struct {
	Action      string
	Package     string
	Test        string
	Elapsed     float64 // seconds
	Output      string
	OutputType  string
	FailedBuild string
	ImportPath  string
}

// Parse reads the events of one run and works out what happened to each test.
func (Adapter) Parse(_ adapter.RunSpec, out adapter.ProcResult) (adapter.RunResult, error) {
	stdout, err := os.Open(out.StdoutPath)
	if err != nil {
		return adapter.RunResult{}, fmt.Errorf("open go test output: %w", err)
	}
	defer stdout.Close()

	events, err := readEvents(stdout)
	if err != nil {
		return adapter.RunResult{}, fmt.Errorf("read go test output: %w", err)
	}
	stderr, err := readStart(out.StderrPath)
	if err != nil {
		return adapter.RunResult{}, fmt.Errorf("read go test errors: %w", err)
	}
	return events.result(out, stderr), nil
}

// readStart returns the first maxText bytes of a file.
func readStart(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxText))
	return string(b), err
}

// eventLog collects the events of one run, grouped by package.
type eventLog struct {
	packages []*packageLog // in the order they first appeared
	byPath   map[string]*packageLog

	failedBuilds []string
	buildOutput  text // compiler errors, and any line that is not JSON
}

// packageLog is what we know about one package.
type packageLog struct {
	path     string
	status   adapter.Status // empty until the package finishes
	timedOut bool           // go test's own time limit stopped it
	capture

	tests  []*testLog // in the order they started
	byName map[string]*testLog
}

// testLog is what we know about one test.
type testLog struct {
	name     string
	status   adapter.Status // empty until the test finishes
	paused   bool           // waiting inside t.Parallel
	duration time.Duration
	capture
}

// readEvents reads events until the end of r and groups them.
func readEvents(r io.Reader) (*eventLog, error) {
	log := &eventLog{byPath: map[string]*packageLog{}}
	err := scan(r, func(e event) error {
		log.add(e)
		return nil
	})
	return log, err
}

// scan calls handle for each line of go test's output, until the end of r or
// until handle returns an error. A line that is not JSON becomes an event with
// only its Output set.
func scan(r io.Reader, handle func(event) error) error {
	// Not a bufio.Scanner: that fails on lines over 64 KB, and a test can print
	// a line of any length.
	reader := bufio.NewReader(r)
	for {
		line, readErr := reader.ReadBytes('\n')
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return readErr
		}
		var e event
		if json.Unmarshal(line, &e) != nil {
			e = event{Output: string(line)}
			if readErr != nil {
				return nil // a last line cut short because the run was killed
			}
		}
		if err := handle(e); err != nil {
			return err
		}
		if readErr != nil {
			return nil
		}
	}
}

// WriteLog writes the text that the tests printed. Lines from packages that ran
// at the same time are mixed, so a heading marks each change of package.
func (Adapter) WriteLog(w io.Writer, run adapter.RunSpec, out adapter.ProcResult) error {
	stdout, err := os.Open(out.StdoutPath)
	if err != nil {
		return fmt.Errorf("open go test output: %w", err)
	}
	defer stdout.Close()

	current := ""
	err = scan(stdout, func(e event) error {
		if e.Output == "" {
			return nil
		}
		if e.Package != "" && e.Package != current {
			current = e.Package
			if _, err := fmt.Fprintf(w, "\n##### package %s\n", current); err != nil {
				return err
			}
		}
		_, err := io.WriteString(w, strings.ReplaceAll(e.Output, run.Workspace, run.ProjectDir))
		return err
	})
	if err != nil {
		return err
	}

	stderr, err := os.Open(out.StderrPath)
	if err != nil {
		return fmt.Errorf("open go test errors: %w", err)
	}
	defer stderr.Close()
	_, err = io.Copy(w, stderr)
	return err
}

// add records one event.
func (l *eventLog) add(e event) {
	if e.Package == "" {
		// A build event. The later package event says which build failed.
		l.buildOutput.add(e.Output)
		return
	}
	p := l.byPath[e.Package]
	if p == nil {
		p = &packageLog{path: e.Package, byName: map[string]*testLog{}}
		l.byPath[e.Package] = p
		l.packages = append(l.packages, p)
	}
	if e.Action == "output" && isTimeout(e.Output) {
		p.timedOut = true
	}
	if e.Test == "" {
		l.addPackageEvent(p, e)
		return
	}
	p.addTestEvent(e)
}

func (l *eventLog) addPackageEvent(p *packageLog, e event) {
	switch e.Action {
	case "output":
		p.write(e)
	case "pass":
		p.status = adapter.StatusPassed
	case "skip":
		p.status = adapter.StatusSkipped // no test files
	case "fail":
		p.status = adapter.StatusFailed
		if e.FailedBuild != "" {
			l.failedBuilds = append(l.failedBuilds, e.FailedBuild)
		}
	}
}

func (p *packageLog) addTestEvent(e event) {
	t := p.byName[e.Test]
	if t == nil {
		t = &testLog{name: e.Test}
		p.byName[e.Test] = t
		p.tests = append(p.tests, t)
	}
	switch e.Action {
	case "output":
		t.write(e)
	case "pause":
		t.paused = true
	case "cont":
		t.paused = false
	case "pass":
		t.finish(adapter.StatusPassed, e)
	case "skip":
		t.finish(adapter.StatusSkipped, e)
	case "fail":
		t.finish(adapter.StatusFailed, e)
	}
}

func (t *testLog) finish(status adapter.Status, e event) {
	t.status = status
	t.duration = time.Duration(e.Elapsed * float64(time.Second))
	if status != adapter.StatusFailed {
		t.capture = capture{} // free the output, nobody will read it
	}
}

// result turns the events into a RunResult.
func (l *eventLog) result(out adapter.ProcResult, stderr string) adapter.RunResult {
	if out.Truncated {
		// Some results are missing, and nothing says which.
		return adapter.RunResult{
			Broken:       true,
			BrokenReason: "the tests printed too much output, so the results are incomplete",
		}
	}
	if len(l.failedBuilds) > 0 {
		return adapter.RunResult{
			Broken:       true,
			BrokenReason: "build failed: " + strings.Join(l.failedBuilds, ", "),
			BrokenOutput: l.buildOutput.String() + stderr,
		}
	}

	var tests []adapter.TestResult
	anyTest := false
	for _, p := range l.packages {
		for _, result := range p.results(out.TimedOut) {
			tests = append(tests, result)
			anyTest = anyTest || result.ID.Name != ""
		}
	}
	if anyTest {
		return adapter.RunResult{Tests: tests}
	}

	reason := "go test found no tests to run"
	if out.ExitCode != 0 {
		reason = "go test ended without any test results"
	}
	output := l.buildOutput.String()
	for _, p := range l.packages {
		output += p.output.String()
	}
	return adapter.RunResult{Broken: true, BrokenReason: reason, BrokenOutput: output + stderr}
}

// results returns one result for each test in the package, plus one for the
// code outside any test. killed says that the whole run was stopped early.
//
// Go reports a failure at every level: when a subtest fails, its parent and its
// package fail too. Counting all three would show one flaky test as three, so a
// failure is reported only at the lowest level that explains it.
func (p *packageLog) results(killed bool) []adapter.TestResult {
	blamed := map[string]adapter.TestResult{}
	explained := map[string]bool{} // tests with a failed subtest
	waiting := map[string]bool{}   // tests with a subtest that is still running
	for _, t := range p.tests {
		if t.status == adapter.StatusFailed {
			blamed[t.name] = p.testResult(t, adapter.StatusFailed, p.failureMessage(t))
			markParents(explained, t.name)
		}
		if t.running() {
			markParents(waiting, t.name)
		}
	}

	// Tests still running when the process ended have no result, so decide who
	// is to blame. Leave out tests that were only waiting for a subtest.
	var running []*testLog
	for _, t := range p.tests {
		if t.running() && !waiting[t.name] {
			running = append(running, t)
		}
	}
	timedOut := p.timedOut || (killed && p.status == "")
	switch {
	case timedOut:
		for _, t := range running {
			blamed[t.name] = p.testResult(t, adapter.StatusFailed, adapter.MessageTimedOut)
		}
	case p.panicInFinishedTest():
		// The test that panicked is already blamed. The others were bystanders.
	case len(running) == 1 && p.status == adapter.StatusFailed:
		t := running[0]
		message := messageCrashed
		if t.panicLine != "" {
			message = t.panicLine
		}
		blamed[t.name] = p.testResult(t, adapter.StatusFailed, message)
	}

	var results []adapter.TestResult
	for _, t := range p.tests {
		if t.status == adapter.StatusFailed && explained[t.name] {
			continue
		}
		if result, ok := blamed[t.name]; ok {
			results = append(results, result)
		} else if t.status != "" {
			results = append(results, p.testResult(t, t.status, ""))
		}
	}

	outside := adapter.TestResult{ID: adapter.TestID{Suite: p.path}}
	switch {
	case p.status == adapter.StatusPassed, p.status == adapter.StatusFailed && len(blamed) > 0:
		outside.Status = adapter.StatusPassed
	case p.status == adapter.StatusFailed:
		outside.Status = adapter.StatusFailed
		outside.Message = p.outsideMessage(running)
		outside.Output = p.output.String()
		for _, t := range running {
			outside.Output += t.output.String()
		}
	default:
		return results // no test files, or the run was killed first
	}
	return append(results, outside)
}

// running reports whether the test started and has no result. A test waiting in
// t.Parallel is not running: it has not been given its turn yet.
func (t *testLog) running() bool {
	return t.status == "" && !t.paused
}

// markParents adds every test above name to set.
func markParents(set map[string]bool, name string) {
	for name = parent(name); name != ""; name = parent(name) {
		set[name] = true
	}
}

func (p *packageLog) testResult(t *testLog, status adapter.Status, message string) adapter.TestResult {
	return adapter.TestResult{
		ID:       adapter.TestID{Suite: p.path, Name: t.name},
		Status:   status,
		Duration: t.duration,
		Message:  message,
		Output:   t.output.String(),
	}
}

// failureMessage returns the reason a finished test failed. When a subtest
// panics, Go prints the panic under its parent, so look there too.
func (p *packageLog) failureMessage(t *testLog) string {
	if message := t.message(); message != "" {
		return message
	}
	for name := parent(t.name); name != ""; name = parent(name) {
		if ancestor := p.byName[name]; ancestor != nil && ancestor.panicLine != "" {
			return ancestor.panicLine
		}
	}
	return messageNoReason
}

// outsideMessage returns the reason the package failed when no single test can
// be blamed. running holds the tests that were cut off.
func (p *packageLog) outsideMessage(running []*testLog) string {
	if p.timedOut {
		return adapter.MessageTimedOut
	}
	if len(running) > 0 {
		reason := "the test process exited"
		for _, t := range running {
			if t.panicLine != "" {
				reason = t.panicLine
			}
		}
		return fmt.Sprintf("%s (%d tests were running)", reason, len(running))
	}
	if message := p.message(); message != "" {
		return message
	}
	return messageOutside
}

// panicInFinishedTest reports whether a test that has a result panicked, which
// ends the whole process.
func (p *packageLog) panicInFinishedTest() bool {
	for _, t := range p.tests {
		if t.status == adapter.StatusFailed && t.panicLine != "" {
			return true
		}
	}
	return false
}

// parent returns the name of the test that contains a subtest, or "" for a
// top-level test.
func parent(name string) string {
	i := strings.LastIndexByte(name, '/')
	if i < 0 {
		return ""
	}
	return name[:i]
}

// capture keeps a test's output and picks out the lines that say what went
// wrong.
type capture struct {
	output    text
	errorLine string // first message printed by t.Error, t.Fatal and similar
	panicLine string
	firstLine string // first line of any other output

	inFirstError bool // the next error-continue line belongs to errorLine
	inTrace      bool // it is part of testify's error trace
}

func (c *capture) write(e event) {
	c.output.add(e.Output)
	line := strings.Join(strings.Fields(e.Output), " ")
	if e.OutputType == "error-continue" {
		c.continueError(line)
		return
	}
	if line == "" || e.OutputType == "frame" || isFrame(e.Output) {
		return
	}
	switch {
	case e.OutputType == "error":
		c.inFirstError = c.errorLine == ""
		setOnce(&c.errorLine, line)
	case strings.HasPrefix(e.Output, "panic: "):
		line, _, _ = strings.Cut(line, " [recovered")
		setOnce(&c.panicLine, line)
	default:
		setOnce(&c.firstLine, line)
	}
}

// continueError adds a further line of the first error to errorLine, so that a
// message of several lines still fits on one.
//
// The testify library, which many projects use, prints a block of labelled
// lines after an empty first line. Only its Error part is useful here.
func (c *capture) continueError(line string) {
	if !c.inFirstError || line == "" {
		return
	}
	switch {
	case strings.HasPrefix(line, "Error Trace:"):
		c.inTrace = true
	case strings.HasPrefix(line, "Error: "):
		c.inTrace = false
		line = strings.TrimPrefix(line, "Error: ")
	case strings.HasPrefix(line, "Test: "), line == "Diff:", len(c.errorLine) > maxMessage:
		c.inFirstError = false
	}
	if c.inFirstError && !c.inTrace {
		c.errorLine += " " + line
	}
}

// message returns the line that best explains a failure, or "" if there is no
// output.
func (c *capture) message() string {
	for _, line := range []string{c.errorLine, c.panicLine, c.firstLine} {
		if line != "" {
			return line
		}
	}
	return ""
}

// text collects output up to maxText bytes.
type text struct {
	kept strings.Builder
	cut  bool
}

func (t *text) add(s string) {
	if room := maxText - t.kept.Len(); len(s) > room {
		s = s[:room]
		t.cut = true
	}
	t.kept.WriteString(s)
}

// String returns the text, with a note at the end if some was dropped.
func (t *text) String() string {
	if t.cut {
		return t.kept.String() + "\n(the rest of the output was dropped)\n"
	}
	return t.kept.String()
}

func setOnce(field *string, value string) {
	if *field == "" {
		*field = value
	}
}

// isFrame reports whether a line was printed by the testing package around the
// test's own output. Older Go versions do not mark these lines in OutputType.
func isFrame(line string) bool {
	line = strings.TrimSpace(line)
	for _, prefix := range []string{"=== ", "--- ", "FAIL\t", "-test.shuffle ", "exit status "} {
		if strings.HasPrefix(line, prefix) {
			return true
		}
	}
	return line == "PASS" || line == "FAIL"
}

// isTimeout reports whether a line announces that go test's own time limit
// fired. The second form appears when the process does not react to the first.
func isTimeout(line string) bool {
	return strings.HasPrefix(line, "panic: test timed out after ") ||
		strings.HasPrefix(line, "*** Test killed with ")
}
