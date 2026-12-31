// Command seedflake finds flaky tests by running a test suite many times in
// different orders and comparing the results test by test.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"runtime/debug"
)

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

Exit codes:
  0  no flaky tests found
  1  flaky tests found, or some whole runs timed out or broke while others worked
  2  could not run: bad flags, build failure, or language not detected
  3  no flaky tests, but some tests fail every time
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run is the whole program apart from os.Exit, so tests can call it. args
// excludes the program name. It returns the exit code.
func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, mainUsage)
		return exitCannotRun
	}
	switch args[0] {
	case "run":
		return runCommand(args[1:], stdout, stderr)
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

// runCommand handles "seedflake run".
func runCommand(args []string, stdout, stderr io.Writer) int {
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

	printSettings(stdout, cfg)
	fmt.Fprintln(stdout, "\nNo tests were run: this version only checks its settings.")
	return exitClean
}

// printSettings writes the settings a run would use.
func printSettings(w io.Writer, cfg config) {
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
	fmt.Fprintf(w, "  language  %s\n", cfg.lang)
	fmt.Fprintf(w, "  target    %s\n", target)
	fmt.Fprintf(w, "  runs      %d\n", cfg.runs)
	fmt.Fprintf(w, "  workers   %d\n", cfg.workers)
	fmt.Fprintf(w, "  timeout   %s per run\n", cfg.timeout)
	fmt.Fprintf(w, "  seeds     %s\n", seed)
	fmt.Fprintf(w, "  reports   %s\n", cfg.outDir)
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
