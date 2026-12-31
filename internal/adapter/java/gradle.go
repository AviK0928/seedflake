package java

import (
	"bufio"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/AviK0928/seedflake/internal/adapter"
)

// initScript is copied into the program when it is built.
//
//go:embed seedflake.init.gradle
var initScript []byte

// The files in a run's scratch folder. The init script uses the same names.
const (
	initScriptFile = "seedflake.init.gradle"
	settingsFile   = "settings.json"
	eventsFile     = "events.jsonl"
	groupsFile     = "groups"
)

// gradleSettings is what the init script needs to know.
type gradleSettings struct {
	Properties map[string]string `json:"properties"` // for the JVM that runs the tests
	MaxText    int               `json:"maxText"`
}

// prepareGradle writes the init script and its settings. There are no old results
// to remove, because each run has its own scratch folder.
func prepareGradle(run adapter.RunSpec) error {
	properties, err := junitProperties(run)
	if err != nil {
		return err
	}
	settings, err := json.Marshal(gradleSettings{Properties: properties, MaxText: maxText})
	if err != nil {
		return fmt.Errorf("encode settings for Gradle: %w", err)
	}
	for name, content := range map[string][]byte{initScriptFile: initScript, settingsFile: settings} {
		if err := os.WriteFile(filepath.Join(run.ScratchDir, name), content, 0o600); err != nil {
			return fmt.Errorf("write Gradle init script: %w", err)
		}
	}
	return nil
}

// gradleCommand returns the command that runs the tests with Gradle.
func gradleCommand(run adapter.RunSpec) adapter.Command {
	args := []string{
		"--init-script", filepath.Join(run.ScratchDir, initScriptFile),
		"--console=plain",
		// Without this, a daemon would stay for hours, in a folder that is about to
		// be deleted. Gradle still starts one, but it ends together with the build.
		"--no-daemon",
		"--continue",       // a module that fails must not stop the others
		"--no-build-cache", // it would replace running the tests with an old result
		"--no-parallel",    // seedflake runs whole suites in parallel instead
		// The init script listens to the tests, which this cache does not allow.
		"-Dorg.gradle.configuration-cache=false",
	}
	tasks := strings.Fields(run.Target)
	if len(tasks) == 0 {
		tasks = []string{"test"}
	}
	args = append(args, tasks...)

	command := adapter.Command{Path: "gradle", Args: args, Dir: run.Workspace, GroupFile: filepath.Join(run.ScratchDir, groupsFile)}
	if isFile(filepath.Join(run.Workspace, "gradlew")) {
		// Through sh, because Git repositories often lack the permission to run
		// the file itself.
		command.Path, command.Args = "sh", append([]string{"./gradlew"}, args...)
	}
	return command
}

// gradleEvent is one line written by the init script.
type gradleEvent struct {
	// Event is "task" when a test task starts, "start" and "finish" for a test,
	// "class" when a class is done, and "note" for a message to the user.
	Event  string
	Task   string // the task's path, such as :core:test
	Module string // the folder of the task's project, or "" for the root
	Class  string
	Name   string

	Result  string // SUCCESS, FAILURE or SKIPPED
	Millis  int64
	Type    string // the class of the exception
	Message string
	Trace   string

	Engine string // the file name of the JUnit Jupiter engine, if there is one
	Text   string
}

// id returns the TestID of the event's test. Gradle writes a method without
// parameters as name(), and Maven as name.
func (e gradleEvent) id() adapter.TestID {
	id := adapter.TestID{Suite: suiteName(e.Module, e.Class)}
	if !isClassLevel(e.Name, e.Class) {
		id.Name = strings.TrimSuffix(e.Name, "()")
	}
	return id
}

// parseGradle reads the init script's events and what Gradle says about the tasks
// that failed.
func parseGradle(run adapter.RunSpec, out adapter.ProcResult) (*results, error) {
	collected := newResults(testLimit(run.Timeout))
	events, err := readGradleEvents(filepath.Join(run.ScratchDir, eventsFile))
	if err != nil {
		return collected, fmt.Errorf("read Gradle events: %w", err)
	}
	stderr, err := os.ReadFile(out.StderrPath)
	if err != nil {
		return collected, fmt.Errorf("read Gradle output: %w", err)
	}

	var crashed []string
	if out.ExitCode != 0 && !out.TimedOut {
		var reason string
		if crashed, reason = gradleFailures(string(stderr)); reason != "" {
			return brokenRun(reason, start(stderr)), nil
		}
	}
	collected.addGradleEvents(events, crashed, out.TimedOut)

	if len(collected.tests) > 0 {
		return collected, nil
	}
	stdout, err := os.ReadFile(out.StdoutPath)
	if err != nil {
		return collected, fmt.Errorf("read Gradle output: %w", err)
	}
	reason := "Gradle found no tests to run"
	if out.TimedOut {
		reason = "the time limit was reached before the first test started"
	}
	return brokenRun(reason, start(append(stdout, stderr...))), nil
}

// start returns the beginning of an output.
func start(output []byte) string { return string(output[:min(len(output), maxText)]) }

// readGradleEvents reads the init script's file. It does not exist if no test
// task was reached.
func readGradleEvents(path string) ([]gradleEvent, error) {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var events []gradleEvent
	reader := bufio.NewReader(f)
	for {
		line, err := reader.ReadBytes('\n')
		if errors.Is(err, io.EOF) {
			return events, nil // anything in line was cut short when the run was killed
		}
		if err != nil {
			return nil, err
		}
		var e gradleEvent
		if err := json.Unmarshal(line, &e); err != nil {
			return nil, fmt.Errorf("line %q: %w", line, err)
		}
		events = append(events, e)
	}
}

// failedTask matches the message for a task that failed, with all its reasons.
// Each reason starts with ">", and one that explains another is indented below it.
var failedTask = regexp.MustCompile(`(?m)^Execution failed for task '([^']+)'.*\n((?:[ >].*\n?)+)`)

// gradleFailures looks at why Gradle failed. It returns the test tasks whose JVM
// crashed, or a reason if something else is wrong. Failing tests alone do not
// make Gradle fail, because the init script sets ignoreFailures.
func gradleFailures(stderr string) (crashed []string, reason string) {
	for _, m := range failedTask.FindAllStringSubmatch(stderr, -1) {
		task, reasons := m[1], m[2]
		switch {
		case strings.HasPrefix(reasons, "> Compilation "):
			return nil, "the code does not compile"
		case testJVMCrashed.MatchString(reasons):
			crashed = append(crashed, task)
		default:
			return nil, "the Gradle build failed"
		}
	}
	if len(crashed) == 0 {
		return nil, "the Gradle build failed"
	}
	return crashed, ""
}

// testJVMCrashed matches the reason for a test JVM that ended early. Gradle 8
// gives it directly, and Gradle 9 below a more general one.
var testJVMCrashed = regexp.MustCompile(`(?m)^ *> Process 'Gradle Test Executor \d+' finished with `)

var engineVersion = regexp.MustCompile(`^junit-jupiter-engine-(.+)\.jar$`)

// addGradleEvents adds the results of a run. crashed holds the test tasks whose
// JVM ended early, and killed says that the whole run was stopped.
func (r *results) addGradleEvents(events []gradleEvent, crashed []string, killed bool) {
	running := map[adapter.TestID]gradleEvent{}
	last := map[string]adapter.TestID{} // the test that started last, for each task
	for _, e := range events {
		id := e.id()
		classID := adapter.TestID{Suite: id.Suite}
		switch e.Event {
		case "task":
			if m := engineVersion.FindStringSubmatch(e.Engine); m != nil {
				r.jupiter = m[1]
			}
			// Stands for the JVM itself, so that one that crashes only sometimes is
			// seen as flaky.
			r.add(adapter.TestResult{ID: adapter.TestID{Suite: e.Task}, Status: adapter.StatusPassed})
		case "note":
			r.notes = append(r.notes, e.Text)
		case "class":
			r.add(adapter.TestResult{ID: classID, Status: adapter.StatusPassed})
		case "start":
			running[id] = e
			last[e.Task] = id
		case "finish":
			delete(running, id)
			r.add(r.gradleResult(id, e))
		}
	}

	for _, task := range crashed {
		result := adapter.TestResult{ID: adapter.TestID{Suite: task}, Status: adapter.StatusFailed, Message: "the test JVM exited outside any test"}
		// Gradle marks a test as skipped if the JVM ended while it was running.
		if i, ok := r.index[last[task]]; ok && r.tests[i].Status == adapter.StatusSkipped {
			result.ID = last[task]
			result.Message = "the test JVM exited during this test"
		}
		r.add(result)
	}
	if killed {
		for id := range running {
			r.add(adapter.TestResult{ID: id, Status: adapter.StatusFailed, Message: adapter.MessageTimedOut})
		}
	}
}

// gradleResult returns the result in a "finish" event.
func (r *results) gradleResult(id adapter.TestID, e gradleEvent) adapter.TestResult {
	duration := time.Duration(e.Millis) * time.Millisecond
	switch e.Result {
	case "FAILURE":
		return r.failure(id, e.Class, duration, problem{Message: e.Message, Type: e.Type, Text: e.Trace})
	case "SKIPPED":
		return adapter.TestResult{ID: id, Status: adapter.StatusSkipped, Duration: duration}
	default:
		return adapter.TestResult{ID: id, Status: adapter.StatusPassed, Duration: duration}
	}
}
