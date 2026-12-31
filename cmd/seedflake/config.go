package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	langAuto = "auto"

	defaultRuns    = 20
	defaultWorkers = 2
	defaultTimeout = 10 * time.Minute
	defaultOut     = ".seedflake"

	// maxSeed is the largest seed any run may use. Python's PYTHONHASHSEED
	// accepts nothing higher. Go and JUnit accept more, but one shared limit
	// means a printed seed works in every language.
	maxSeed = math.MaxUint32
)

// languages lists the accepted --lang values.
var languages = []string{langAuto, "go", "java", "python"}

// config holds the validated settings for the run command.
type config struct {
	projectDir string // absolute path of the project under test
	lang       string // one of languages
	runs       int
	workers    int // never more than runs
	timeout    time.Duration
	seed       int64 // base seed; run i, counting from 0, uses seed+i
	seedRandom bool  // true when the user gave no --seed
	target     string
	outDir     string // absolute path of the report folder

	// args are the arguments that the user gave, quoted for a shell, without
	// the ones that repeatCommand sets.
	args string
}

// newRunFlags declares the run command's flags, storing their values in cfg.
func newRunFlags(cfg *config) *flag.FlagSet {
	flags := flag.NewFlagSet("run", flag.ContinueOnError)
	// main prints errors and help itself, so silence the flag package.
	flags.SetOutput(io.Discard)

	flags.StringVar(&cfg.lang, "lang", langAuto, "")
	flags.IntVar(&cfg.runs, "runs", defaultRuns, "")
	flags.IntVar(&cfg.workers, "workers", defaultWorkers, "")
	flags.DurationVar(&cfg.timeout, "timeout", defaultTimeout, "")
	flags.Int64Var(&cfg.seed, "seed", 0, "")
	flags.StringVar(&cfg.target, "target", "", "")
	flags.StringVar(&cfg.outDir, "out", defaultOut, "")
	return flags
}

// parseRunConfig turns the arguments after "run" into a validated config.
// It returns flag.ErrHelp if the user asked for help. randomSeed is called only
// when --seed is absent; tests pass a fixed function.
func parseRunConfig(args []string, randomSeed func() int64) (config, error) {
	var cfg config
	flags := newRunFlags(&cfg)

	paths, err := parseInterleaved(flags, args)
	if err != nil {
		return config{}, err
	}
	if len(paths) > 1 {
		return config{}, fmt.Errorf("expected one project path, got %d: %s", len(paths), strings.Join(paths, ", "))
	}
	path := "."
	if len(paths) == 1 {
		path = paths[0]
	}

	given := map[string]bool{}
	flags.Visit(func(f *flag.Flag) { given[f.Name] = true })
	if !given["seed"] {
		cfg.seed = randomSeed()
		cfg.seedRandom = true
	}

	if err := cfg.validate(); err != nil {
		return config{}, err
	}
	if cfg.projectDir, err = resolveProjectDir(path); err != nil {
		return config{}, err
	}
	if cfg.outDir, err = resolveOutDir(cfg.outDir, given["out"], cfg.projectDir); err != nil {
		return config{}, err
	}

	// More workers than runs would only create copies nobody uses. This is not
	// an error because "--runs 1" must work with the default worker count.
	cfg.workers = min(cfg.workers, cfg.runs)
	cfg.args = keptArgs(paths, flags)
	return cfg, nil
}

// keptArgs returns the arguments to use again when repeating a run.
func keptArgs(paths []string, flags *flag.FlagSet) string {
	args := []string{"run"}
	for _, path := range paths {
		args = append(args, shellQuote(path))
	}
	flags.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "runs", "workers", "seed":
		default:
			args = append(args, "--"+f.Name, shellQuote(f.Value.String()))
		}
	})
	return strings.Join(args, " ")
}

// repeatCommand returns the command that does the same with other settings.
// program is how the user started seedflake.
func (c config) repeatCommand(program string, workers, runs int, seed int64) string {
	command := fmt.Sprintf("%s %s --seed %d --runs %d", shellQuote(program), c.args, seed, runs)
	if runs > 1 {
		command += fmt.Sprintf(" --workers %d", workers)
	}
	return command
}

// shellQuote returns text in a form that a shell reads as one word.
func shellQuote(text string) string {
	safe := func(r rune) bool {
		return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("-_./:=@%+,", r)
	}
	if text != "" && strings.IndexFunc(text, func(r rune) bool { return !safe(r) }) < 0 {
		return text
	}
	return "'" + strings.ReplaceAll(text, "'", `'\''`) + "'"
}

// parseInterleaved parses flags that may come before or after positional
// arguments, and returns the positional ones. The flag package alone stops at
// the first positional argument, so "run ./app --runs 5" would ignore --runs.
func parseInterleaved(flags *flag.FlagSet, args []string) ([]string, error) {
	var positional []string
	for {
		if err := flags.Parse(args); err != nil {
			return nil, err
		}
		if flags.NArg() == 0 {
			return positional, nil
		}
		positional = append(positional, flags.Arg(0))
		args = flags.Args()[1:]
	}
}

// validate checks the values that do not depend on the file system.
func (c config) validate() error {
	if !slices.Contains(languages, c.lang) {
		return fmt.Errorf("--lang must be one of %s, got %q", strings.Join(languages, ", "), c.lang)
	}
	if c.runs < 1 {
		return fmt.Errorf("--runs must be at least 1, got %d", c.runs)
	}
	if c.workers < 1 {
		return fmt.Errorf("--workers must be at least 1, got %d", c.workers)
	}
	if c.timeout <= 0 {
		return fmt.Errorf("--timeout must be more than 0, got %s", c.timeout)
	}
	if c.seed < 0 || c.seed > maxSeed {
		return fmt.Errorf("--seed must be between 0 and %d, got %d", int64(maxSeed), c.seed)
	}
	// Written as a subtraction so that a huge --runs cannot overflow.
	if int64(c.runs)-1 > maxSeed-c.seed {
		return fmt.Errorf("--seed %d with --runs %d goes past the largest usable seed, %d", c.seed, c.runs, int64(maxSeed))
	}
	return nil
}

// lastSeed returns the seed of the final run.
func (c config) lastSeed() int64 {
	return c.seed + int64(c.runs) - 1
}

// resolveProjectDir returns the absolute form of path after checking that it is
// an existing folder.
func resolveProjectDir(path string) (string, error) {
	if path == "" {
		return "", errors.New("project path is empty")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("resolve project path %q: %w", path, err)
	}
	info, err := os.Stat(abs)
	if err != nil {
		return "", fmt.Errorf("open project: %w", err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("project path %s is not a folder", abs)
	}
	return abs, nil
}

// resolveOutDir returns the absolute path of the report folder. The default
// lives inside the project. A path the user typed is relative to the current
// folder, as in any other command-line tool. The folder need not exist yet.
func resolveOutDir(out string, given bool, projectDir string) (string, error) {
	if out == "" {
		return "", errors.New("--out is empty")
	}
	if !given {
		out = filepath.Join(projectDir, out)
	}
	abs, err := filepath.Abs(out)
	if err != nil {
		return "", fmt.Errorf("resolve --out %q: %w", out, err)
	}
	if abs == projectDir {
		return "", errors.New("--out must not be the project folder itself")
	}
	info, err := os.Stat(abs)
	if errors.Is(err, fs.ErrNotExist) {
		return abs, nil
	}
	if err != nil {
		return "", fmt.Errorf("check --out: %w", err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("--out %s exists and is not a folder", abs)
	}
	return abs, nil
}

// newRandomSeed picks a base seed. It stays under 2^31 to keep it short enough
// to retype and to leave room below maxSeed for the runs that follow.
func newRandomSeed() int64 {
	return rand.Int64N(1 << 31)
}
