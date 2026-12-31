package python

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/AviK0928/seedflake/internal/adapter"
)

const (
	messageCrashed = "the test process exited during this test"

	// maxText is the most text kept of each of pytest's own outputs.
	maxText = 32 << 10

	// maxNotes is the most notes about single tests in one run.
	maxNotes = 5
)

// event is one line written by the plugin. Which fields are set depends on
// Event:
//
//	start           ID                          a test starts
//	stage           ID, When, Seconds, result   its setup, call or teardown ended
//	finish          ID                          the test is over
//	shared          ID, result                  a fixture shared by tests was torn down
//	collect_error   ID, Output                  a file could not be loaded
//	internal_error  Output                      pytest itself crashed
//	note            Text                        something the user should know
//
// A result is Outcome, Message, Output and XFail.
type event struct {
	Event   string
	ID      string // pytest's node ID, or a file for shared fixtures
	When    string
	Seconds float64
	Outcome adapter.Status
	Message string
	Output  string
	XFail   bool // the test is marked as expected to fail
	Text    string
}

// Parse reads the plugin's events and works out what happened to each test.
//
// It ignores out.Truncated: the results do not come from what pytest printed, so
// printing too much loses none of them.
func (Adapter) Parse(run adapter.RunSpec, out adapter.ProcResult) (adapter.RunResult, error) {
	log, err := readEvents(filepath.Join(run.ScratchDir, eventsFile))
	if err != nil {
		return adapter.RunResult{}, fmt.Errorf("read pytest events: %w", err)
	}
	var printed printedText
	for path, text := range map[string]*string{
		out.StdoutPath: &printed.stdout,
		out.StderrPath: &printed.stderr,
		filepath.Join(run.ScratchDir, stacksFile): &printed.stacks,
	} {
		if *text, err = readStart(path); err != nil {
			return adapter.RunResult{}, fmt.Errorf("read pytest output: %w", err)
		}
	}
	python, _ := interpreter(run.ProjectDir)
	return log.result(out, printed, python), nil
}

// printedText is the start of what a run printed.
type printedText struct {
	stdout, stderr string
	stacks         string // what each thread was doing when the run was stopped
}

// readStart returns the first maxText bytes of a file, or "" if it does not
// exist.
func readStart(path string) (string, error) {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxText))
	return string(b), err
}

// eventLog collects the events of one run.
type eventLog struct {
	tests  []*testLog // in the order they started
	byID   map[string]*testLog
	shared map[string]event // the result for each file with shared fixtures

	collectErrors []event
	internalError *event
	notes         []string
}

// testLog is what we know about one test.
type testLog struct {
	id       string
	stages   []event
	finished bool
}

// readEvents reads the plugin's file. If the file does not exist, pytest never
// got as far as loading the plugin, and the log is empty.
func readEvents(path string) (*eventLog, error) {
	log := &eventLog{byID: map[string]*testLog{}, shared: map[string]event{}}
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return log, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()

	// Not a bufio.Scanner, which fails on lines over 64 KB.
	reader := bufio.NewReader(f)
	for {
		line, err := reader.ReadBytes('\n')
		if errors.Is(err, io.EOF) {
			return log, nil // anything in line was cut short when the run was killed
		}
		if err != nil {
			return nil, err
		}
		var e event
		if err := json.Unmarshal(line, &e); err != nil {
			return nil, fmt.Errorf("line %q: %w", line, err)
		}
		log.add(e)
	}
}

func (l *eventLog) add(e event) {
	switch e.Event {
	case "start", "stage", "finish":
		t := l.byID[e.ID]
		if t == nil {
			t = &testLog{id: e.ID}
			l.byID[e.ID] = t
			l.tests = append(l.tests, t)
		}
		if e.Event == "stage" {
			t.stages = append(t.stages, e)
		}
		t.finished = e.Event == "finish"
	case "shared":
		if l.shared[e.ID].Outcome != adapter.StatusFailed {
			l.shared[e.ID] = e
		}
	case "collect_error":
		l.collectErrors = append(l.collectErrors, e)
	case "internal_error":
		l.internalError = &e
	case "note":
		l.notes = append(l.notes, e.Text)
	}
}

// result turns the events into a RunResult.
func (l *eventLog) result(out adapter.ProcResult, printed printedText, python string) adapter.RunResult {
	if reason, output := l.broken(out, printed, python); reason != "" {
		return adapter.RunResult{Broken: true, BrokenReason: reason, BrokenOutput: output, Notes: l.notes}
	}
	result := adapter.RunResult{Notes: l.notes}
	unexpected := 0
	for _, t := range l.tests {
		result.Tests = append(result.Tests, t.result(out.TimedOut, printed))
		if t.passedUnexpectedly() && unexpected < maxNotes {
			unexpected++
			result.Notes = append(result.Notes, fmt.Sprintf(
				"%s is marked xfail but passed at least once. It is not counted as flaky, because the mark allows both.", t.id))
		}
	}
	for suite, e := range l.shared {
		result.Tests = append(result.Tests, adapter.TestResult{
			ID:      adapter.TestID{Suite: suite},
			Status:  e.Outcome,
			Message: e.Message,
			Output:  e.Output,
		})
	}
	return result
}

// broken returns why the run has no usable results, with the output that
// explains it, or "" if it is usable.
func (l *eventLog) broken(out adapter.ProcResult, printed printedText, python string) (reason, output string) {
	all := printed.stdout + printed.stderr
	switch {
	case len(l.collectErrors) > 0:
		reason = "pytest could not load " + l.collectErrors[0].ID
		if more := len(l.collectErrors) - 1; more > 0 {
			reason += fmt.Sprintf(" and %d more", more)
		}
		for _, e := range l.collectErrors {
			output += "--- " + e.ID + " ---\n" + e.Output + "\n"
		}
		return reason, output
	case l.internalError != nil:
		return "pytest crashed with an internal error", l.internalError.Output
	case len(l.tests) > 0:
		return "", ""
	case out.TimedOut:
		return "the time limit was reached before the first test started", all + printed.stacks
	case strings.Contains(printed.stderr, "No module named pytest"):
		return "pytest is not installed for " + python, all
	case out.ExitCode == 0 || out.ExitCode == 5: // 5 is pytest's code for no tests
		return "pytest found no tests to run", all
	default:
		return "pytest ended before running any tests", all
	}
}

// result returns the test's outcome. killed says that the whole run was stopped
// early.
func (t *testLog) result(killed bool, printed printedText) adapter.TestResult {
	suite, name, _ := strings.Cut(t.id, "::")
	result := adapter.TestResult{ID: adapter.TestID{Suite: suite, Name: name}, Status: adapter.StatusPassed}
	for _, stage := range t.stages {
		result.Duration += time.Duration(stage.Seconds * float64(time.Second))
		if stage.Outcome == adapter.StatusSkipped && !stage.XFail {
			result.Status = adapter.StatusSkipped
		}
	}
	for _, stage := range t.stages {
		if stage.Outcome == adapter.StatusFailed {
			result.Status = adapter.StatusFailed
			result.Message = stage.Message
			if stage.When != "call" {
				result.Message = stage.When + ": " + stage.Message
			}
			result.Output = stage.Output
			return result // the first failure usually causes the others
		}
	}
	if !t.finished {
		// pytest runs one test at a time, so this one was running at the end.
		result.Status = adapter.StatusFailed
		result.Message, result.Output = messageCrashed, printed.stderr
		if killed {
			result.Message, result.Output = adapter.MessageTimedOut, printed.stacks
		}
	}
	return result
}

// passedUnexpectedly reports whether the test passed although it is marked as
// expected to fail. With strict=True pytest itself makes that a failure.
func (t *testLog) passedUnexpectedly() bool {
	for _, stage := range t.stages {
		if stage.XFail && stage.Outcome == adapter.StatusPassed {
			return true
		}
	}
	return false
}

// WriteLog writes what pytest printed, and where the tests were stuck if the run
// was stopped at its time limit.
func (Adapter) WriteLog(w io.Writer, run adapter.RunSpec, out adapter.ProcResult) error {
	restore := strings.NewReplacer(run.Workspace, run.ProjectDir)
	for _, path := range []string{out.StdoutPath, out.StderrPath} {
		if err := copyLines(w, path, restore); err != nil {
			return fmt.Errorf("copy pytest output: %w", err)
		}
	}
	if !out.TimedOut {
		return nil
	}
	if _, err := io.WriteString(w, "\n\n##### where each thread was when the run was stopped\n"); err != nil {
		return err
	}
	if err := copyLines(w, filepath.Join(run.ScratchDir, stacksFile), restore); err != nil {
		return fmt.Errorf("copy pytest stacks: %w", err)
	}
	return nil
}

// copyLines copies the file at path, if it exists, to w.
func copyLines(w io.Writer, path string, replacer *strings.Replacer) error {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	reader := bufio.NewReader(f)
	for {
		line, readErr := reader.ReadString('\n')
		if _, err := replacer.WriteString(w, line); err != nil {
			return err
		}
		if errors.Is(readErr, io.EOF) {
			return nil
		}
		if readErr != nil {
			return readErr
		}
	}
}
