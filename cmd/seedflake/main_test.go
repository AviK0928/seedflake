package main

import (
	"bytes"
	"flag"
	"strings"
	"testing"
)

func TestRunExitCodesAndOutput(t *testing.T) {
	dir := t.TempDir()
	tests := []struct {
		name       string
		args       []string
		wantCode   int
		wantStdout string // part of stdout; empty means stdout must be empty
		wantStderr string // part of stderr; empty means stderr must be empty
	}{
		{"valid run", []string{"run", dir, "--seed", "100", "--runs", "5"}, 0, "100 to 104, one per run", ""},
		{"single run", []string{"run", dir, "--seed", "100", "--runs", "1"}, 0, "seeds     100\n", ""},
		{"random seed is printed", []string{"run", dir}, 0, "(picked at random)", ""},
		{"version", []string{"--version"}, 0, "seedflake ", ""},
		{"help", []string{"--help"}, 0, "Usage:", ""},
		{"run help", []string{"run", "--help"}, 0, "Exit codes:", ""},
		{"no arguments", nil, 2, "", "Usage:"},
		{"unknown command", []string{"hunt"}, 2, "", `unknown command or flag "hunt"`},
		{"bad flag value", []string{"run", dir, "--runs", "0"}, 2, "", "--runs must be at least 1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if code := run(tt.args, &stdout, &stderr); code != tt.wantCode {
				t.Errorf("exit code = %d, want %d", code, tt.wantCode)
			}
			checkOutput(t, "stdout", stdout.String(), tt.wantStdout)
			checkOutput(t, "stderr", stderr.String(), tt.wantStderr)
		})
	}
}

func checkOutput(t *testing.T, name, got, want string) {
	t.Helper()
	if want == "" && got != "" {
		t.Errorf("%s = %q, want nothing", name, got)
	}
	if !strings.Contains(got, want) {
		t.Errorf("%s = %q, want it to contain %q", name, got, want)
	}
}

// The help text is written by hand, so check that no flag is missing from it.
func TestRunUsageListsEveryFlag(t *testing.T) {
	newRunFlags(&config{}).VisitAll(func(f *flag.Flag) {
		if !strings.Contains(runUsage, "\n  --"+f.Name+" ") {
			t.Errorf("--%s is missing from the help text", f.Name)
		}
	})
}
