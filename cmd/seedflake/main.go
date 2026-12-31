// Command seedflake finds flaky tests by running a test suite many times in
// different orders and comparing the results test by test.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime/debug"
	"syscall"

	"github.com/AviK0928/seedflake/internal/adapter"
	"github.com/AviK0928/seedflake/internal/adapter/golang"
	"github.com/AviK0928/seedflake/internal/analyze"
	"github.com/AviK0928/seedflake/internal/pool"
	"github.com/AviK0928/seedflake/internal/report"
	"github.com/AviK0928/seedflake/internal/workspace"
)

// adapters lists the supported languages.
var adapters = []adapter.Adapter{golang.Adapter{}}

// Exit codes. Scripts and CI jobs depend on these values.
const (
	exitClean     = 0 // no flaky tests found
	exitFlaky     = 1 // flaky tests found, or only some runs timed out or broke
	exitCannotRun = 2 // bad flags, build failure, or language not detected
	exitFailing   = 3 // no flaky tests, but some fail every time
)

const mainUsage = `seedflake finds flaky tests in Go, Java and Python projects.

Usage:
  seedflake run [path] [flags]
  seedflake --version
  seedflake --help

Run "seedflake run --help" for the flags.
`

const runUsage = `Run a test suite many times in different orders and report the flaky tests.

Usage:
  seedflake run [path] [flags]

path is the project to test (default: the current folder).

Flags:
  --lang NAME      auto, go, java or python (default auto)
  --runs N         how many times to run the suite (default 20)
  --workers N      how many runs happen at once (default 2)
  --timeout TIME   limit for one run of the suite, such as 90s or 5m (default 10m)
  --seed N         base seed; runs use N, N+1, N+2 and so on (default random)
  --target WHAT    Go packages, a pytest path, or a Maven or Gradle task
                   (default: the whole suite)
  --out DIR        folder for reports and failing-run logs
                   (default .seedflake inside the project)
                   (not used yet: this version prints its results)

Exit codes:
  0  no flaky tests found
  1  flaky tests found, or some whole runs timed out or broke while others worked
  2  could not run: bad flags, build failure, or language not detected
  3  no flaky tests, but some tests fail every time
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	context.AfterFunc(ctx, func() {
		// Restore the normal behaviour, so that a second Ctrl-C quits at once.
		stop()
		fmt.Fprintln(os.Stderr, "\nStopping. Press Ctrl-C again to quit without cleaning up.")
	})
	os.Exit(run(ctx, os.Args[1:], os.Stdout, os.Stderr))
}

// run is the whole program apart from os.Exit, so tests can call it. args
// excludes the program name. It returns the exit code.
func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, mainUsage)
		return exitCannotRun
	}
	switch args[0] {
	case "run":
		return runCommand(ctx, args[1:], stdout, stderr)
	case "--version", "-version":
		fmt.Fprintln(stdout, "seedflake", version())
		return exitClean
	case "--help", "-help", "-h", "help":
		fmt.Fprint(stdout, mainUsage)
		return exitClean
	default:
		fmt.Fprintf(stderr, "seedflake: unknown command or flag %q\n", args[0])
		fmt.Fprintln(stderr, `Run "seedflake --help" for usage.`)
		return exitCannotRun
	}
}

// runCommand handles "seedflake run". The report goes to stdout. Progress and
// errors go to stderr.
func runCommand(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	cfg, err := parseRunConfig(args, newRandomSeed)
	if errors.Is(err, flag.ErrHelp) {
		fmt.Fprint(stdout, runUsage)
		return exitClean
	}
	if err != nil {
		fmt.Fprintf(stderr, "seedflake: %v\n", err)
		fmt.Fprintln(stderr, `Run "seedflake run --help" for usage.`)
		return exitCannotRun
	}
	chosen, err := chooseAdapter(cfg)
	if err != nil {
		fmt.Fprintf(stderr, "seedflake: %v\n", err)
		return exitCannotRun
	}

	printSettings(stdout, cfg, chosen.Name())
	runs, err := doRuns(ctx, cfg, chosen, stderr)
	interrupted := errors.Is(err, context.Canceled)
	if err != nil && !interrupted {
		fmt.Fprintf(stderr, "seedflake: %v\n", err)
		return exitCannotRun
	}
	if interrupted {
		fmt.Fprintf(stderr, "Interrupted after %d of %d runs.\n", len(runs), cfg.runs)
		if len(runs) == 0 {
			return exitCannotRun
		}
	}

	fmt.Fprintln(stdout)
	if runs[0].Result.Broken {
		report.Broken(stdout, runs[0].Result)
		return exitCannotRun
	}
	summary := analyze.Analyze(runs)
	report.Table(stdout, summary, report.Settings{Workers: cfg.workers, Seed: cfg.seed})
	return exitCode(summary, interrupted)
}

// doRuns copies the project, runs its tests and removes the copies, showing
// progress on stderr. It can return finished runs together with an error.
func doRuns(ctx context.Context, cfg config, chosen adapter.Adapter, stderr io.Writer) ([]adapter.Run, error) {
	copies, err := workspace.Create(ctx, cfg.projectDir, cfg.workers, cfg.outDir)
	if err != nil {
		return nil, err
	}
	defer func() {
		// Not worth losing the results for.
		if err := copies.Remove(); err != nil {
			fmt.Fprintf(stderr, "seedflake: %v\n", err)
		}
	}()

	progress := report.NewProgress(stderr, cfg.runs, cfg.workers)
	defer progress.Finish()
	return pool.Run(ctx, pool.Options{
		Adapter:    chosen,
		ProjectDir: cfg.projectDir,
		Copies:     copies,
		Target:     cfg.target,
		Runs:       cfg.runs,
		Seed:       cfg.seed,
		Timeout:    cfg.timeout,
		OnRun:      progress.Add,
	})
}

// chooseAdapter finds the adapter for the project, following --lang.
func chooseAdapter(cfg config) (adapter.Adapter, error) {
	if cfg.lang == langAuto {
		return adapter.Detect(adapters, cfg.projectDir)
	}
	return adapter.Find(adapters, cfg.lang)
}

// exitCode turns the results into the program's exit code.
func exitCode(s analyze.Summary, interrupted bool) int {
	someTimedOut := len(s.TimedOut) > 0 && len(s.TimedOut) < s.Runs
	switch {
	case s.Count(analyze.Flaky) > 0 || len(s.Broken) > 0 || someTimedOut:
		return exitFlaky
	case interrupted:
		// Not all the runs happened, so this must not look like a clean result.
		return exitCannotRun
	case s.Count(analyze.Failing) > 0:
		return exitFailing
	case len(s.TimedOut) > 0:
		// Every run was cut short and no test is to blame: the limit is too low.
		return exitCannotRun
	default:
		return exitClean
	}
}

// printSettings writes the settings of this run, so that it can be repeated.
func printSettings(w io.Writer, cfg config, language string) {
	seed := fmt.Sprintf("%d", cfg.seed)
	if cfg.runs > 1 {
		seed = fmt.Sprintf("%d to %d, one per run", cfg.seed, cfg.lastSeed())
	}
	if cfg.seedRandom {
		seed += " (picked at random)"
	}
	target := cfg.target
	if target == "" {
		target = "whole suite"
	}

	fmt.Fprintln(w, "Settings")
	fmt.Fprintf(w, "  project   %s\n", cfg.projectDir)
	fmt.Fprintf(w, "  language  %s\n", language)
	fmt.Fprintf(w, "  target    %s\n", target)
	fmt.Fprintf(w, "  runs      %d\n", cfg.runs)
	fmt.Fprintf(w, "  workers   %d\n", cfg.workers)
	fmt.Fprintf(w, "  seeds     %s\n", seed)
	fmt.Fprintf(w, "  timeout   %s per run\n", cfg.timeout)
	fmt.Fprintln(w)
}

// version returns the version the Go toolchain recorded in the binary. It comes
// from the Git tag or commit, so there is no version number to keep up to date.
func version() string {
	info, ok := debug.ReadBuildInfo()
	if !ok || info.Main.Version == "" {
		return "(unknown)"
	}
	return info.Main.Version
}
