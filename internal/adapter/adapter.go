// Package adapter defines the boundary between seedflake's language-neutral
// core and the code that knows how to run and read one kind of test suite.
//
// Everything outside this package and its subpackages works only with the types
// declared here, so supporting another language means writing another Adapter
// and changing nothing else.
package adapter

import (
	"io"
	"slices"
	"time"
)

// Adapter knows how to run one language's test suite and read its results.
//
// For each run the caller uses Prepare, Command and Parse, in that order and
// with the same RunSpec. Several runs happen at once, each with its own
// RunSpec, so an Adapter must be safe for concurrent use. The simplest way to
// achieve that is to keep no state.
type Adapter interface {
	// Name returns the adapter's name as used by the --lang flag, such as "go".
	Name() string

	// Detect reports whether dir looks like a project this adapter can test.
	// It must only read from dir.
	Detect(dir string) bool

	// Prepare gets the workspace ready for one run. It removes results left by
	// the previous run and writes any helper files into run.ScratchDir.
	Prepare(run RunSpec) error

	// Command returns the command that runs the suite once. It only describes
	// the command. The caller starts it, enforces the timeout and captures the
	// output.
	Command(run RunSpec) (Command, error)

	// Parse reads what a run produced. It must also work for a run that was
	// killed, returning every result it can recover.
	//
	// A broken run is a normal outcome and is reported through
	// RunResult.Broken. The error is only for problems in seedflake itself,
	// such as an output file it cannot open.
	Parse(run RunSpec, out ProcResult) (RunResult, error)

	// WriteLog writes what the run printed to w, as plain text for a person to
	// read.
	WriteLog(w io.Writer, run RunSpec, out ProcResult) error
}

// RunSpec describes one run of the whole test suite.
type RunSpec struct {
	// Index is the run's position, starting at 0.
	Index int

	// Seed sets the test order for this run. It is the base seed plus Index, so
	// the first run uses the base seed itself.
	Seed int64

	// ProjectDir is the absolute path of the user's original project. Adapters
	// must treat it as read-only. The Python adapter needs it to find the
	// project's virtual environment, which is not copied.
	ProjectDir string

	// Workspace is the absolute path of the project copy this run uses. Later
	// runs on the same worker reuse it.
	Workspace string

	// ScratchDir is an absolute path to an empty folder belonging to this run
	// alone. Helper files, such as a pytest plugin or a Gradle init script, go
	// here and not in Workspace.
	ScratchDir string

	// Target narrows the run to part of the suite. Its meaning depends on the
	// language. An empty Target means the whole suite.
	Target string

	// Timeout is the limit the caller enforces on this run. Adapters need it
	// when the test tool has a limit of its own that could fire first, as
	// go test does.
	Timeout time.Duration
}

// Command describes a process to start. It is never passed through a shell.
type Command struct {
	// Path is the program to run. A name without a slash is looked up in PATH.
	Path string

	// Args are the arguments, not including the program name.
	Args []string

	// Env holds extra variables as "KEY=value". They are added to seedflake's
	// own environment and win over variables with the same name.
	Env []string

	// Dir is the absolute path of the folder to run in.
	Dir string

	// GroupFile is for a command that starts processes outside its own process
	// group, as Gradle does with its daemon. The command writes the IDs of their
	// groups to this file, one on each line, and the caller ends those groups
	// together with the command. It may be empty.
	GroupFile string
}

// ProcResult describes how a process ended and where its output is.
type ProcResult struct {
	// ExitCode is the process's exit code, or -1 if a signal ended it.
	ExitCode int

	// TimedOut is true when the run was killed for exceeding its time limit.
	TimedOut bool

	// Truncated is true when the process printed more than the output limit, so
	// the files hold only the beginning.
	Truncated bool

	// Duration is how long the process ran.
	Duration time.Duration

	// StdoutPath and StderrPath are files holding the output. They are paths
	// because the output of a large suite may not fit well in memory.
	StdoutPath string
	StderrPath string
}

// RunResult is everything learned from one run of the suite.
type RunResult struct {
	// Tests holds at most one entry per TestID. If a tool reports the same test
	// more than once in a run, any failure makes that entry StatusFailed.
	Tests []TestResult

	// Broken is true when the run produced no usable results, for example
	// because the code did not compile. Callers must then ignore Tests.
	Broken bool

	// BrokenReason says in one line why the run is broken. It is empty when
	// Broken is false.
	BrokenReason string

	// BrokenOutput is the text that explains BrokenReason, ready to show to the
	// user, such as the compiler's errors. It is empty when Broken is false.
	BrokenOutput string

	// Notes are messages the user should see in the report, such as "JUnit 4
	// tests were not shuffled".
	Notes []string
}

// Run is one finished run: what was asked for and what came of it.
type Run struct {
	Spec     RunSpec
	Result   RunResult
	TimedOut bool // the whole run was stopped at its time limit
	Duration time.Duration

	// Log is the path of the run's log inside the report folder, or "" if no log
	// was kept.
	Log string
}

// Failed reports whether anything went wrong in the run.
func (r Run) Failed() bool {
	return r.Result.Broken || r.TimedOut || slices.ContainsFunc(r.Result.Tests, func(t TestResult) bool {
		return t.Status == StatusFailed
	})
}

// TestID identifies a test across runs. It is comparable, so it can be used as
// a map key.
type TestID struct {
	// Suite is the group the test belongs to: a Go package, a Python file or a
	// Java class. It must be specific enough that two different tests in the
	// project never share a TestID.
	Suite string

	// Name is the test's name within Suite, including any subtest or parameter.
	//
	// An empty Name stands for the code in Suite that runs outside any test,
	// such as shared setup. It fails when the suite fails and no test can be
	// blamed for it.
	Name string
}

// TestResult is the outcome of one test in one run.
type TestResult struct {
	// ID identifies the test.
	ID TestID

	// Status is the outcome.
	Status Status

	// Duration is how long the test took, or 0 if unknown.
	Duration time.Duration

	// Message is a short failure reason used to group failures. It is
	// MessageTimedOut for a hung test and empty for a test that passed.
	Message string

	// Output is the full failure detail, such as a stack trace.
	Output string
}

// MessageTimedOut is the TestResult.Message for a hung test: one that started
// but had no result when its run was killed. Its status is StatusFailed.
const MessageTimedOut = "timed out"

// Status is the outcome of one test in one run. The zero value is not a valid
// Status, so a result that was never filled in cannot pass for a real one.
type Status string

// The possible outcomes. There is no status for a hung test, because a hung
// test counts as a failure.
const (
	StatusPassed  Status = "passed"
	StatusFailed  Status = "failed"
	StatusSkipped Status = "skipped"
)
