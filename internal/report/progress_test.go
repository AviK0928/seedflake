package report

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/AviK0928/seedflake/internal/adapter"
)

// finishedRun is a run of the given length with one test in it.
func finishedRun(seed int64, status adapter.Status, duration time.Duration) adapter.Run {
	return adapter.Run{
		Spec:     adapter.RunSpec{Seed: seed},
		Result:   adapter.RunResult{Tests: []adapter.TestResult{{ID: adapter.TestID{Name: "T"}, Status: status}}},
		Duration: duration,
	}
}

func TestProgress(t *testing.T) {
	broken := finishedRun(103, adapter.StatusPassed, 0)
	broken.Result.Broken = true
	runs := []adapter.Run{
		finishedRun(100, adapter.StatusPassed, 60*time.Second),
		finishedRun(102, adapter.StatusFailed, 80*time.Second),
		finishedRun(101, adapter.StatusPassed, 100*time.Second),
		broken,
	}
	tests := []struct {
		name string
		live bool
		want string
	}{
		{"plain", false, "" +
			"1/4 runs, 0 flaky so far, about 1m30s left (seed 100: all passed)\n" +
			"2/4 runs, 1 flaky so far, about 1m10s left (seed 102: 1 failed)\n" +
			"3/4 runs, 1 flaky so far, about 40s left (seed 101: all passed)\n" +
			"4/4 runs, 1 flaky so far (seed 103: broken)\n"},
		{"live", true, "" +
			"\r0/4 runs\x1b[K" +
			"\r1/4 runs, 0 flaky so far, about 1m30s left\x1b[K" +
			"\r2/4 runs, 1 flaky so far, about 1m10s left\x1b[K" +
			"\r3/4 runs, 1 flaky so far, about 40s left\x1b[K" +
			"\r4/4 runs, 1 flaky so far\x1b[K" +
			"\r\x1b[K"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got bytes.Buffer
			p := newProgress(&got, tt.live, len(runs), 2)
			for _, run := range runs {
				p.Add(run)
			}
			p.Finish()
			if got.String() != tt.want {
				t.Errorf("got  %q\nwant %q", got.String(), tt.want)
			}
		})
	}
}

func TestIsTerminal(t *testing.T) {
	file, err := os.Create(filepath.Join(t.TempDir(), "log"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if isTerminal(file) {
		t.Error("a file counts as a terminal")
	}
	if isTerminal(&bytes.Buffer{}) {
		t.Error("a buffer counts as a terminal")
	}
}
