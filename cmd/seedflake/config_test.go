package main

import (
	"errors"
	"flag"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

const testSeed = 1234

func fixedSeed() int64 { return testSeed }

func TestParseRunConfigDefaults(t *testing.T) {
	dir := t.TempDir()

	got, err := parseRunConfig([]string{dir}, fixedSeed)
	if err != nil {
		t.Fatalf("parseRunConfig: %v", err)
	}

	want := config{
		projectDir: dir,
		lang:       "auto",
		runs:       20,
		workers:    2,
		timeout:    10 * time.Minute,
		seed:       testSeed,
		seedRandom: true,
		outDir:     filepath.Join(dir, ".seedflake"),
		args:       "run " + shellQuote(dir),
	}
	if got != want {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
}

func TestParseRunConfigAllFlags(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(t.TempDir(), "reports")
	want := config{
		projectDir: dir,
		lang:       "go",
		runs:       50,
		workers:    4,
		timeout:    90 * time.Second,
		seed:       7,
		target:     "./internal/...",
		outDir:     out,
		args:       "run " + shellQuote(dir) + " --lang go --out " + shellQuote(out) + " --target ./internal/... --timeout 1m30s",
	}

	flagArgs := []string{
		"--lang", "go", "--runs", "50", "--workers=4", "--timeout", "90s",
		"--seed", "7", "--target", "./internal/...", "--out", out,
	}
	tests := []struct {
		name string
		args []string
	}{
		{"path before flags", append([]string{dir}, flagArgs...)},
		{"path after flags", append(append([]string{}, flagArgs...), dir)},
		{"path between flags", append(append(append([]string{}, flagArgs[:4]...), dir), flagArgs[4:]...)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseRunConfig(tt.args, fixedSeed)
			if err != nil {
				t.Fatalf("parseRunConfig: %v", err)
			}
			if got != want {
				t.Errorf("got  %+v\nwant %+v", got, want)
			}
		})
	}
}

func TestParseRunConfigUsesCurrentFolder(t *testing.T) {
	t.Chdir(t.TempDir())
	// Ask for the folder instead of reusing the TempDir path: on macOS the two
	// can differ, because /var is a symlink to /private/var.
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}

	got, err := parseRunConfig(nil, fixedSeed)
	if err != nil {
		t.Fatalf("parseRunConfig: %v", err)
	}
	if got.projectDir != cwd {
		t.Errorf("projectDir = %q, want %q", got.projectDir, cwd)
	}
}

func TestParseRunConfigOutIsRelativeToCurrentFolder(t *testing.T) {
	project := t.TempDir()
	t.Chdir(t.TempDir())
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}

	got, err := parseRunConfig([]string{project, "--out", "reports"}, fixedSeed)
	if err != nil {
		t.Fatalf("parseRunConfig: %v", err)
	}
	if want := filepath.Join(cwd, "reports"); got.outDir != want {
		t.Errorf("outDir = %q, want %q", got.outDir, want)
	}
}

func TestParseRunConfigLimitsWorkersToRuns(t *testing.T) {
	got, err := parseRunConfig([]string{t.TempDir(), "--runs", "1"}, fixedSeed)
	if err != nil {
		t.Fatalf("parseRunConfig: %v", err)
	}
	if got.workers != 1 {
		t.Errorf("workers = %d, want 1", got.workers)
	}
}

func TestParseRunConfigSeed(t *testing.T) {
	tests := []struct {
		name       string
		args       []string
		wantSeed   int64
		wantLast   int64
		wantRandom bool
	}{
		{"absent", nil, testSeed, testSeed + 19, true},
		{"zero is a real seed", []string{"--seed", "0"}, 0, 19, false},
		{"largest for one run", []string{"--seed", "4294967295", "--runs", "1"}, math.MaxUint32, math.MaxUint32, false},
		{"largest for two runs", []string{"--seed", "4294967294", "--runs", "2"}, math.MaxUint32 - 1, math.MaxUint32, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseRunConfig(append([]string{t.TempDir()}, tt.args...), fixedSeed)
			if err != nil {
				t.Fatalf("parseRunConfig: %v", err)
			}
			if got.seed != tt.wantSeed || got.lastSeed() != tt.wantLast || got.seedRandom != tt.wantRandom {
				t.Errorf("seed = %d, lastSeed = %d, seedRandom = %t; want %d, %d, %t",
					got.seed, got.lastSeed(), got.seedRandom, tt.wantSeed, tt.wantLast, tt.wantRandom)
			}
		})
	}
}

func TestParseRunConfigErrors(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "file.txt")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name    string
		args    []string
		wantErr string // part of the message
	}{
		{"unknown language", []string{dir, "--lang", "rust"}, `--lang must be one of auto, go, java, python, got "rust"`},
		{"zero runs", []string{dir, "--runs", "0"}, "--runs must be at least 1"},
		{"negative runs", []string{dir, "--runs", "-3"}, "--runs must be at least 1"},
		{"runs not a number", []string{dir, "--runs", "many"}, `invalid value "many"`},
		{"zero workers", []string{dir, "--workers", "0"}, "--workers must be at least 1"},
		{"zero timeout", []string{dir, "--timeout", "0s"}, "--timeout must be more than 0"},
		{"timeout without a unit", []string{dir, "--timeout", "10"}, `invalid value "10"`},
		{"negative seed", []string{dir, "--seed", "-1"}, "--seed must be between 0 and 4294967295"},
		{"seed too large", []string{dir, "--seed", "4294967296"}, "--seed must be between 0 and 4294967295"},
		{"last seed too large", []string{dir, "--seed", "4294967295", "--runs", "2"}, "goes past the largest usable seed"},
		{"runs large enough to overflow", []string{dir, "--runs", strconv.Itoa(math.MaxInt)}, "goes past the largest usable seed"},
		{"unknown flag", []string{dir, "--retries", "3"}, "flag provided but not defined"},
		{"flag without a value", []string{dir, "--runs"}, "flag needs an argument"},
		{"two paths", []string{dir, dir}, "expected one project path, got 2"},
		{"empty path", []string{""}, "project path is empty"},
		{"missing path", []string{filepath.Join(dir, "nope")}, "no such file or directory"},
		{"path is a file", []string{file}, "is not a folder"},
		{"empty out", []string{dir, "--out", ""}, "--out is empty"},
		{"out is a file", []string{dir, "--out", file}, "exists and is not a folder"},
		{"out is the project", []string{dir, "--out", dir}, "must not be the project folder"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := parseRunConfig(tt.args, fixedSeed)
			if err == nil {
				t.Fatalf("got no error, want one containing %q", tt.wantErr)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("error = %q, want it to contain %q", err, tt.wantErr)
			}
		})
	}
}

func TestRepeatCommand(t *testing.T) {
	project := filepath.Join(t.TempDir(), "my app")
	if err := os.Mkdir(project, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(filepath.Dir(project))

	tests := []struct {
		name string
		args []string
		runs int
		want string
	}{
		{"one run", []string{"--runs", "50", "--workers", "4", "--seed", "7"}, 1,
			"./bin/seedflake run --seed 107 --runs 1"},
		{"several runs", nil, 20,
			"./bin/seedflake run --seed 107 --runs 20 --workers 1"},
		{"path and flags are kept", []string{"my app", "--target", "./a ./b", "--timeout", "90s"}, 1,
			"./bin/seedflake run 'my app' --target './a ./b' --timeout 1m30s --seed 107 --runs 1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := parseRunConfig(tt.args, fixedSeed)
			if err != nil {
				t.Fatal(err)
			}
			if got := cfg.repeatCommand("./bin/seedflake", 1, tt.runs, 107); got != tt.want {
				t.Errorf("got  %s\nwant %s", got, tt.want)
			}
		})
	}
}

func TestShellQuote(t *testing.T) {
	for text, want := range map[string]string{
		"./app":      "./app",
		"":           "''",
		"my app":     "'my app'",
		"it's":       `'it'\''s'`,
		"$(rm x);`y": "'$(rm x);`y'",
	} {
		if got := shellQuote(text); got != want {
			t.Errorf("shellQuote(%q) = %s, want %s", text, got, want)
		}
	}
}

func TestParseRunConfigHelp(t *testing.T) {
	for _, arg := range []string{"-h", "-help", "--help"} {
		if _, err := parseRunConfig([]string{arg}, fixedSeed); !errors.Is(err, flag.ErrHelp) {
			t.Errorf("%s: error = %v, want flag.ErrHelp", arg, err)
		}
	}
}

func TestNewRandomSeedIsInRange(t *testing.T) {
	for range 1000 {
		if seed := newRandomSeed(); seed < 0 || seed >= 1<<31 {
			t.Fatalf("seed %d is out of range", seed)
		}
	}
}
