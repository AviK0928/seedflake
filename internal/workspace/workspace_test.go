package workspace

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
)

func TestCreateSkipsWhatTheTestsDoNotNeed(t *testing.T) {
	project := t.TempDir()
	write(t, project,
		"main.go",
		"build/source.go", // no build file beside it, so a real source folder
		"target/source.go",
		".github/ci.yml",
		".git/HEAD",
		"sub/.git",
		"pkg/__pycache__/a.pyc",
		".pytest_cache/x",
		"my-env/pyvenv.cfg",
		"my-env/bin/python",
		"venv/not_an_environment.py",
		"maven/pom.xml",
		"maven/target/App.class",
		"maven/src/target/Target.java",
		"gradle/build.gradle.kts",
		"gradle/build/App.class",
		"gradle/.gradle/cache",
		"reports/old.json",
	)

	set := create(t, project, 1, filepath.Join(project, "reports"))
	want := []string{
		".github/ci.yml",
		"build/source.go",
		"gradle/build.gradle.kts",
		"main.go",
		"maven/pom.xml",
		"maven/src/target/Target.java",
		"target/source.go",
		"venv/not_an_environment.py",
	}
	if got := files(t, set.Copies[0]); !slices.Equal(got, want) {
		t.Errorf("copied files:\n  %s\nwant:\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

func TestCreateMakesSeparateCopies(t *testing.T) {
	project := t.TempDir()
	write(t, project, "a.txt")

	set := create(t, project, 3)
	if len(set.Copies) != 3 {
		t.Fatalf("got %d copies, want 3", len(set.Copies))
	}
	write(t, set.Copies[0], "new.txt")
	for _, dir := range []string{project, set.Copies[1], set.Copies[2]} {
		if got := files(t, dir); !slices.Equal(got, []string{"a.txt"}) {
			t.Errorf("%s contains %v, want only a.txt", dir, got)
		}
	}
	if got, want := filepath.Base(set.Copies[1]), filepath.Base(project); got != want {
		t.Errorf("the copy is called %q, want %q", got, want)
	}
}

func TestCreateKeepsPermissions(t *testing.T) {
	project := t.TempDir()
	write(t, project, "script.sh", "shared.txt", "locked/file.txt")
	want := map[string]fs.FileMode{
		"script.sh":  0o755,
		"shared.txt": 0o666, // the usual umask would turn this into 0644
		"locked":     0o555,
	}
	for name, mode := range want {
		if err := os.Chmod(filepath.Join(project, name), mode); err != nil {
			t.Fatal(err)
		}
	}
	// Otherwise the test's own cleanup could not delete the file inside.
	t.Cleanup(func() { os.Chmod(filepath.Join(project, "locked"), 0o755) })

	set := create(t, project, 1)
	for name, mode := range want {
		info, err := os.Stat(filepath.Join(set.Copies[0], name))
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != mode {
			t.Errorf("%s has permissions %o, want %o", name, got, mode)
		}
	}
	// create checks that Remove works, which the read-only folder makes hard.
}

func TestCreateKeepsSymlinks(t *testing.T) {
	outside := t.TempDir()
	write(t, outside, "shared.txt")
	project := t.TempDir()
	write(t, project, "real.txt", "sub/x.txt")
	toOutside, err := filepath.Rel(project, filepath.Join(outside, "shared.txt"))
	if err != nil {
		t.Fatal(err)
	}

	link(t, "real.txt", filepath.Join(project, "relative"))
	link(t, filepath.Join(project, "real.txt"), filepath.Join(project, "absolute"))
	link(t, "../real.txt", filepath.Join(project, "sub", "up"))
	link(t, toOutside, filepath.Join(project, "outside"))
	link(t, "missing", filepath.Join(project, "dangling"))
	link(t, ".", filepath.Join(project, "loop"))

	dst := create(t, project, 1).Copies[0]

	want := map[string]string{
		"relative": "real.txt",
		"absolute": filepath.Join(dst, "real.txt"), // not the user's own file
		"sub/up":   "../real.txt",
		"outside":  filepath.Join(outside, "shared.txt"),
		"dangling": "missing",
		"loop":     ".",
	}
	for name, target := range want {
		got, err := os.Readlink(filepath.Join(dst, name))
		if err != nil {
			t.Error(err)
		} else if got != target {
			t.Errorf("%s links to %q, want %q", name, got, target)
		}
	}
}

// Opening a named pipe blocks until something writes to it.
func TestCreateIgnoresNamedPipes(t *testing.T) {
	project := t.TempDir()
	write(t, project, "a.txt")
	if err := syscall.Mkfifo(filepath.Join(project, "pipe"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := files(t, create(t, project, 1).Copies[0]); !slices.Equal(got, []string{"a.txt"}) {
		t.Errorf("copied %v, want only a.txt", got)
	}
}

func TestCreateWhenTheTemporaryFolderIsInTheProject(t *testing.T) {
	project := t.TempDir()
	write(t, project, "a.txt", "tmp/b.txt")
	t.Setenv("TMPDIR", filepath.Join(project, "tmp"))

	set := create(t, project, 2)
	for _, dir := range set.Copies {
		if got := files(t, dir); !slices.Equal(got, []string{"a.txt", "tmp/b.txt"}) {
			t.Errorf("copied %v, want a.txt and tmp/b.txt", got)
		}
	}
}

func TestCreateCleansUpWhenItFails(t *testing.T) {
	temp := t.TempDir()
	t.Setenv("TMPDIR", temp)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if _, err := Create(ctx, t.TempDir(), 2); !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want context.Canceled", err)
	}
	entries, err := os.ReadDir(temp)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) > 0 {
		t.Errorf("left behind: %v", entries)
	}
}

// create calls Create and checks that Remove deletes everything afterwards.
func create(t *testing.T, project string, n int, skip ...string) *Set {
	t.Helper()
	set, err := Create(context.Background(), project, n, skip...)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	t.Cleanup(func() {
		if err := set.Remove(); err != nil {
			t.Errorf("Remove: %v", err)
		}
		if _, err := os.Stat(set.root); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s still exists", set.root)
		}
	})
	return set
}

// write creates files, and the folders they need, below dir.
func write(t *testing.T, dir string, names ...string) {
	t.Helper()
	for _, name := range names {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(name), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func link(t *testing.T, target, path string) {
	t.Helper()
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
}

// files lists every file below dir in sorted order, without the folders.
func files(t *testing.T, dir string) []string {
	t.Helper()
	var names []string
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		names = append(names, rel)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(names)
	return names
}
