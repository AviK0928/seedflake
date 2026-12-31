package main

import (
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const pythonExample = "../../examples/python-flaky"

// needPytest makes sure that "python3" has pytest and its plugins, by putting
// the example's virtual environment first in PATH if there is one.
func needPytest(t *testing.T) {
	t.Helper()
	bin, err := filepath.Abs(filepath.Join(pythonExample, ".venv", "bin"))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	out, err := exec.Command("python3", "-c", "import pytest, xdist, pytest_rerunfailures").CombinedOutput()
	if err == nil {
		return
	}
	message := fmt.Sprintf("pytest is not ready. Run: uv sync --project examples/python-flaky\n%s", out)
	if os.Getenv("CI") != "" {
		t.Fatal(message) // in CI a skipped test would go unnoticed
	}
	t.Skip(message)
}

// pythonProject creates a project from file names and their contents.
func pythonProject(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		writeFile(t, path, content)
	}
	return dir
}

func TestRunFindsFlakyPythonTests(t *testing.T) {
	needPytest(t)
	out := t.TempDir()
	code, stdout, _ := runProgram(t, "run", pythonExample, "--seed", "108", "--runs", "8", "--out", out)
	if code != exitFlaky {
		t.Errorf("exit code = %d, want %d", code, exitFlaky)
	}
	for _, want := range []string{
		"3 flaky, 1 failing, 4 stable, 1 skipped\n",
		"  test_users.py test_registry_starts_empty\n    failed 4 of 8 runs: 50%,",
		"assert 1 == 0\n",
		"  test_users.py test_sometimes_slow\n    failed 2 of 8 runs: 25%,",
		// How often this one fails depends on the Python version.
		"  test_users.py test_roles\n",
		"Failing every time\n  test_users.py test_always_fails\n",
	} {
		checkOutput(t, "stdout", stdout, want)
	}

	// Repeating a seed repeats the result, also for the order of sets.
	for _, seed := range []string{"108", "110"} {
		_, first, _ := runProgram(t, "run", pythonExample, "--seed", seed, "--runs", "1", "--out", out)
		_, second, _ := runProgram(t, "run", pythonExample, "--seed", seed, "--runs", "1", "--out", out)
		if first != second {
			t.Errorf("seed %s gave two different results:\n%s\n%s", seed, first, second)
		}
	}
}

// The run is killed while test_hangs is running. The results from before that
// must survive, and the child process must not.
func TestRunKillsAHangingPythonTest(t *testing.T) {
	needPytest(t)
	pidFile := filepath.Join(t.TempDir(), "child")
	project := pythonProject(t, map[string]string{
		"conftest.py": `
def pytest_collection_modifyitems(items):
    items.sort(key=lambda item: item.name == "test_hangs")  # put it last
`,
		"test_app.py": fmt.Sprintf(`
import subprocess

def test_passes():
    pass

def test_fails():
    assert False

def test_hangs():
    child = subprocess.Popen(["sleep", "300"])
    with open(%q, "w") as f:
        f.write(str(child.pid))
    child.wait()
`, pidFile),
	})
	code, stdout, _ := runProgram(t, "run", project, "--runs", "1", "--timeout", "15s")
	if code != exitFailing {
		t.Errorf("exit code = %d, want %d", code, exitFailing)
	}
	for _, want := range []string{
		"0 flaky, 2 failing, 1 stable, 0 skipped\n",
		"  test_app.py test_hangs\n      1x  timed out\n",
		"Runs stopped at the time limit, counted as far as they got\n",
	} {
		checkOutput(t, "stdout", stdout, want)
	}
	checkProcessEnded(t, pidFile)

	// The log says where the test was stuck.
	logs, err := filepath.Glob(filepath.Join(project, ".seedflake", "logs", "run-001-*.log"))
	if err != nil || len(logs) != 1 {
		t.Fatalf("logs: %v, %v", logs, err)
	}
	log, err := os.ReadFile(logs[0])
	if err != nil {
		t.Fatal(err)
	}
	checkOutput(t, "log", string(log), "in test_hangs")
}

func TestRunStopsWhenAPythonFileDoesNotLoad(t *testing.T) {
	needPytest(t)
	project := pythonProject(t, map[string]string{
		"conftest.py":  "",
		"test_good.py": "def test_good():\n    pass\n",
		"test_bad.py":  "import missing_package\n",
	})
	code, stdout, stderr := runProgram(t, "run", project, "--runs", "5")
	if code != exitCannotRun {
		t.Errorf("exit code = %d, want %d", code, exitCannotRun)
	}
	checkOutput(t, "stdout", stdout, "The reason: pytest could not load test_bad.py\n")
	checkOutput(t, "stdout", stdout, "No module named 'missing_package'")
	if strings.Contains(stderr, "2/5 runs") {
		t.Error("the broken run was repeated")
	}
}

// The project asks for parallel tests, for retries and to stop at the first
// failure. Each of those would give wrong results.
func TestRunOverridesPytestPlugins(t *testing.T) {
	needPytest(t)
	project := pythonProject(t, map[string]string{
		"pytest.ini": "[pytest]\naddopts = -n 2 --reruns 3 -x\n",
		"test_app.py": `
import os
import pytest

attempts = []

def test_retried():
    attempts.append("option")
    assert attempts.count("option") > 1

@pytest.mark.flaky(reruns=3)
def test_marked():
    attempts.append("mark")
    assert attempts.count("mark") > 1

def test_one_process():
    assert "PYTEST_XDIST_WORKER" not in os.environ
`,
	})
	code, stdout, _ := runProgram(t, "run", project, "--runs", "2")
	if code != exitFailing {
		t.Errorf("exit code = %d, want %d", code, exitFailing)
	}
	for _, want := range []string{
		"0 flaky, 2 failing, 1 stable, 0 skipped\n",
		"Note: pytest-xdist was turned off.",
		"Note: Retries by pytest-rerunfailures were not allowed",
	} {
		checkOutput(t, "stdout", stdout, want)
	}
}

// The project is installed in its own .venv in a way that leads imports to the
// original folder, as "uv sync" and "pip install -e" do. The tests must still
// use the copy, and nothing may be written to the original.
func TestRunTestsTheCopyOfAnInstalledProject(t *testing.T) {
	needPytest(t)
	project := pythonProject(t, map[string]string{
		"pyproject.toml":      "[project]\nname = \"app\"\nversion = \"1\"\n",
		"src/app/__init__.py": "",
		"tests/test_app.py": `
import os
import subprocess
import sys
import app

def test_import():
    folder = os.path.dirname(app.__file__)
    assert folder.startswith(os.getcwd())
    open(os.path.join(folder, "written_by_test"), "w").close()

def test_child_process():
    where = subprocess.check_output([sys.executable, "-c", "import app; print(app.__file__)"], text=True)
    assert where.startswith(os.getcwd())
`,
	})
	command := exec.Command("python3", "-c", `
import os, sys, sysconfig, venv
project = sys.argv[1]
venv.create(os.path.join(project, ".venv"), symlinks=True)
packages = os.path.join(project, ".venv", os.path.relpath(sysconfig.get_path("purelib"), sys.prefix))
with open(os.path.join(packages, "app.pth"), "w") as f:
    f.write(sysconfig.get_path("purelib") + "\n" + os.path.join(project, "src") + "\n")
`, project)
	if out, err := command.CombinedOutput(); err != nil {
		t.Fatalf("create virtual environment: %v\n%s", err, out)
	}
	before := listFiles(t, project)

	code, stdout, _ := runProgram(t, "run", project, "--runs", "2", "--out", t.TempDir())
	if code != exitClean {
		t.Errorf("exit code = %d, want %d\n%s", code, exitClean, stdout)
	}
	checkOutput(t, "stdout", stdout, "2 stable")
	if after := listFiles(t, project); !maps.Equal(before, after) {
		t.Errorf("the project changed:\nbefore %v\nafter  %v", before, after)
	}
}

// listFiles returns every file below dir with the time it was last changed.
func listFiles(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err == nil {
			files[path] = info.ModTime().String()
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}
