// Package python is the adapter for Python projects. It runs pytest with a small
// plugin of its own, which shuffles the tests and writes down what happens.
package python

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/AviK0928/seedflake/internal/adapter"
)

// plugin is copied into the program when it is built, so that there is still
// only one file to install.
//
//go:embed seedflake_plugin.py
var plugin []byte

// The files in a run's scratch folder. The plugin uses the same names.
const (
	pluginFile   = "seedflake_plugin.py"
	settingsFile = "settings.json"
	eventsFile   = "events.jsonl"
	stacksFile   = "stacks.txt"
)

// Adapter runs Python test suites with pytest. It keeps no state.
type Adapter struct{}

var _ adapter.Adapter = Adapter{}

// Name returns "python".
func (Adapter) Name() string { return "python" }

// projectFiles are the files that mark the root of a Python project.
var projectFiles = []string{
	"pyproject.toml", "setup.py", "setup.cfg", "requirements.txt",
	"pytest.ini", ".pytest.ini", "pytest.toml", ".pytest.toml", "tox.ini", "conftest.py",
}

// Detect reports whether dir is the root of a Python project.
func (Adapter) Detect(dir string) bool {
	for _, name := range projectFiles {
		if info, err := os.Stat(filepath.Join(dir, name)); err == nil && info.Mode().IsRegular() {
			return true
		}
	}
	return false
}

// settings is what the plugin needs to know. It gets a file and not environment
// variables, because the tests could see and change those.
type settings struct {
	Seed      int64  `json:"seed"`
	Project   string `json:"project"`
	Workspace string `json:"workspace"`
}

// Prepare writes the plugin and its settings. There are no old results to
// remove, because each run has its own scratch folder.
func (Adapter) Prepare(run adapter.RunSpec) error {
	content, err := json.Marshal(settings{Seed: run.Seed, Project: run.ProjectDir, Workspace: run.Workspace})
	if err != nil {
		return fmt.Errorf("encode plugin settings: %w", err)
	}
	for name, content := range map[string][]byte{pluginFile: plugin, settingsFile: content} {
		if err := os.WriteFile(filepath.Join(run.ScratchDir, name), content, 0o600); err != nil {
			return fmt.Errorf("write pytest plugin: %w", err)
		}
	}
	return nil
}

// Command returns the pytest command for one run. The target is one pytest path,
// such as tests/test_cart.py or tests/test_cart.py::test_total.
func (Adapter) Command(run adapter.RunSpec) (adapter.Command, error) {
	args := []string{
		"-m", "pytest",
		"-p", strings.TrimSuffix(pluginFile, ".py"),
		"--maxfail=0", // the project may have set -x, which stops at the first failure
		// Options such as --lf and --ff use the results of the last run, which
		// must not affect this one.
		"-o", "cache_dir=" + filepath.Join(run.ScratchDir, "cache"),
	}
	if run.Target != "" {
		// A full path would lead to the user's own files.
		args = append(args, strings.Replace(run.Target, run.ProjectDir, run.Workspace, 1))
	}

	path, venv := interpreter(run.ProjectDir)
	env := []string{
		"PYTHONPATH=" + joinPaths(run.ScratchDir, os.Getenv("PYTHONPATH")),
		"PYTHONHASHSEED=" + strconv.FormatInt(run.Seed, 10), // decides the order of sets
		"PYTHONUNBUFFERED=1", // keep what was printed if the run is killed
		// Keep compiled files out of the user's .venv. The folder is in the copy
		// so that later runs on this worker can use them again.
		"PYTHONPYCACHEPREFIX=" + filepath.Join(run.Workspace, ".seedflake-pycache"),
	}
	if venv != "" {
		// The same as activating it, for tests that start programs from it.
		env = append(env, "VIRTUAL_ENV="+venv, "PATH="+joinPaths(filepath.Join(venv, "bin"), os.Getenv("PATH")))
	}
	return adapter.Command{Path: path, Args: args, Env: env, Dir: run.Workspace}, nil
}

// interpreter returns the Python to use and its virtual environment, or "" if
// that is not in the project. The python3 in PATH belongs to an environment that
// the user has activated, if there is one.
func interpreter(projectDir string) (path, venv string) {
	for _, name := range []string{".venv", "venv"} {
		venv := filepath.Join(projectDir, name)
		if _, err := os.Stat(filepath.Join(venv, "pyvenv.cfg")); err == nil {
			return filepath.Join(venv, "bin", "python"), venv
		}
	}
	return "python3", ""
}

// joinPaths puts first in front of a list of paths, which may be empty. An empty
// entry would mean the current folder, so it must not add one.
func joinPaths(first, rest string) string {
	if rest == "" {
		return first
	}
	return first + string(os.PathListSeparator) + rest
}
