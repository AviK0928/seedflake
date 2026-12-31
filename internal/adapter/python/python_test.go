package python

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/AviK0928/seedflake/internal/adapter"
)

func TestDetect(t *testing.T) {
	for _, name := range []string{"pyproject.toml", "requirements.txt", "conftest.py"} {
		dir := t.TempDir()
		if (Adapter{}).Detect(dir) {
			t.Error("detected a Python project in an empty folder")
		}
		touch(t, filepath.Join(dir, name))
		if !(Adapter{}).Detect(dir) {
			t.Errorf("did not detect a folder with %s", name)
		}
	}
}

func TestCommand(t *testing.T) {
	project := t.TempDir()
	t.Setenv("PATH", "/bin")
	t.Setenv("PYTHONPATH", "")
	run := adapter.RunSpec{ProjectDir: project, Workspace: "/work", ScratchDir: "/scratch", Seed: 42}
	args := []string{"-m", "pytest", "-p", "seedflake_plugin", "--maxfail=0", "-o", "cache_dir=/scratch/cache"}
	env := []string{"PYTHONPATH=/scratch", "PYTHONHASHSEED=42", "PYTHONUNBUFFERED=1", "PYTHONPYCACHEPREFIX=/work/.seedflake-pycache"}

	check := func(t *testing.T, want adapter.Command) {
		t.Helper()
		got, err := Adapter{}.Command(run)
		if err != nil {
			t.Fatal(err)
		}
		if got.Path != want.Path || got.Dir != "/work" {
			t.Errorf("Path = %q, Dir = %q, want %q, /work", got.Path, got.Dir, want.Path)
		}
		if !slices.Equal(got.Args, want.Args) {
			t.Errorf("Args = %q\nwant   %q", got.Args, want.Args)
		}
		if !slices.Equal(got.Env, want.Env) {
			t.Errorf("Env = %q\nwant  %q", got.Env, want.Env)
		}
	}
	t.Run("no virtual environment", func(t *testing.T) {
		check(t, adapter.Command{Path: "python3", Args: args, Env: env})
	})
	t.Run("target", func(t *testing.T) {
		run := &run
		run.Target = "tests/test_a.py::test_b[x y]"
		check(t, adapter.Command{Path: "python3", Args: append(slices.Clone(args), run.Target), Env: env})
		// A full path into the project must not test the original.
		run.Target = filepath.Join(project, "tests")
		check(t, adapter.Command{Path: "python3", Args: append(slices.Clone(args), "/work/tests"), Env: env})
		run.Target = ""
	})
	t.Run("existing PYTHONPATH", func(t *testing.T) {
		t.Setenv("PYTHONPATH", "/lib")
		check(t, adapter.Command{Path: "python3", Args: args, Env: append([]string{"PYTHONPATH=/scratch:/lib"}, env[1:]...)})
	})
	t.Run("virtual environment", func(t *testing.T) {
		venv := filepath.Join(project, ".venv")
		if err := os.Mkdir(venv, 0o755); err != nil {
			t.Fatal(err)
		}
		touch(t, filepath.Join(venv, "pyvenv.cfg"))
		check(t, adapter.Command{
			Path: filepath.Join(venv, "bin", "python"),
			Args: args,
			Env:  append(slices.Clone(env), "VIRTUAL_ENV="+venv, "PATH="+filepath.Join(venv, "bin")+":/bin"),
		})
	})
}

func touch(t *testing.T, path string) {
	t.Helper()
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
}
