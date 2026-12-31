// Package golang is the adapter for Go projects. It runs "go test -json" and
// reads the events that it prints.
package golang

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/AviK0928/seedflake/internal/adapter"
)

// Adapter runs Go test suites. It keeps no state.
type Adapter struct{}

var _ adapter.Adapter = Adapter{}

// Name returns "go".
func (Adapter) Name() string { return "go" }

// Detect reports whether dir is the root of a Go module.
func (Adapter) Detect(dir string) bool {
	info, err := os.Stat(filepath.Join(dir, "go.mod"))
	return err == nil && info.Mode().IsRegular()
}

// Prepare does nothing: go test leaves no result files behind.
func (Adapter) Prepare(adapter.RunSpec) error { return nil }

// Command returns the go test command for one run. The target is one or more
// packages separated by spaces.
func (Adapter) Command(run adapter.RunSpec) (adapter.Command, error) {
	args := []string{
		"test",
		"-json",
		"-count=1", // never reuse a cached result
		"-shuffle=" + strconv.FormatInt(run.Seed, 10),
		// Applies to each package. When it fires, Go names the running tests.
		"-timeout=" + run.Timeout.String(),
	}
	packages := strings.Fields(run.Target)
	if len(packages) == 0 {
		packages = []string{"./..."}
	}
	return adapter.Command{
		Path: "go",
		Args: append(args, packages...),
		Dir:  run.Workspace,
	}, nil
}
