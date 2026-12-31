package report

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AviK0928/seedflake/internal/adapter"
)

func open(t *testing.T, path string) *Folder {
	t.Helper()
	folder, err := OpenFolder(path)
	if err != nil {
		t.Fatalf("OpenFolder: %v", err)
	}
	return folder
}

func save(t *testing.T, folder *Folder, index int, text string) string {
	t.Helper()
	name, err := folder.SaveLog(adapter.RunSpec{Index: index, Seed: 100 + int64(index)}, func(w io.Writer) error {
		_, err := io.WriteString(w, text)
		return err
	})
	if err != nil {
		t.Fatalf("SaveLog: %v", err)
	}
	return name
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func TestFolderWritesReportsAndLogs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "new", "reports")
	folder := open(t, path)
	name := save(t, folder, 6, "the log")
	if want := "logs/run-007-seed-106.log"; name != want {
		t.Errorf("log is called %s, want %s", name, want)
	}
	if got, err := os.ReadFile(filepath.Join(path, name)); err != nil || string(got) != "the log" {
		t.Errorf("log = %q, %v", got, err)
	}
	if err := folder.Write(sampleReport()); err != nil {
		t.Fatalf("Write: %v", err)
	}
	for _, file := range []string{"report.json", "report.md"} {
		if !exists(filepath.Join(path, file)) {
			t.Errorf("%s is missing", file)
		}
	}
}

func TestOpenFolderRemovesOnlyItsOwnOldFiles(t *testing.T) {
	path := t.TempDir()
	folder := open(t, path)
	log := save(t, folder, 0, "old")
	if err := folder.Write(sampleReport()); err != nil {
		t.Fatal(err)
	}
	users := []string{"notes.txt", "logs/server.log"}
	for _, file := range users {
		if err := os.WriteFile(filepath.Join(path, file), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	open(t, path)
	for _, file := range []string{log, "report.json", "report.md"} {
		if exists(filepath.Join(path, file)) {
			t.Errorf("the old %s is still there", file)
		}
	}
	for _, file := range users {
		if !exists(filepath.Join(path, file)) {
			t.Errorf("the user's %s was removed", file)
		}
	}
}

func TestOpenFolderKeepsAnExistingGitignore(t *testing.T) {
	path := t.TempDir()
	file := filepath.Join(path, ".gitignore")
	if err := os.WriteFile(file, []byte("mine\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	open(t, path)
	if got, err := os.ReadFile(file); err != nil || string(got) != "mine\n" {
		t.Errorf(".gitignore = %q, %v, want it unchanged", got, err)
	}
}

// Ask git itself whether the reports would be committed.
func TestGitIgnoresTheReports(t *testing.T) {
	project := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = project
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	git("init", "--quiet")
	folder := open(t, filepath.Join(project, ".seedflake"))
	save(t, folder, 0, "log")
	if err := folder.Write(sampleReport()); err != nil {
		t.Fatal(err)
	}
	if got := git("status", "--porcelain", "--untracked-files=all"); got != "" {
		t.Errorf("git would commit:\n%s", got)
	}

	// A file of the user's own in the same folder must not be hidden.
	if err := os.WriteFile(filepath.Join(project, ".seedflake", "notes.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if got := git("status", "--porcelain", "--untracked-files=all"); !strings.Contains(got, "notes.txt") {
		t.Error("git ignores the user's own file")
	}
}

func TestSaveLogCutsLongLogs(t *testing.T) {
	path := t.TempDir()
	name := save(t, open(t, path), 0, strings.Repeat("x", maxLog+1))
	got, err := os.ReadFile(filepath.Join(path, name))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) < maxLog || len(got) > maxLog+100 || !strings.HasSuffix(string(got), "cut the log here, after 10 MB)\n") {
		t.Errorf("log has %d bytes and ends with %q", len(got), got[len(got)-50:])
	}
}

func TestSaveLogReportsErrors(t *testing.T) {
	problem := errors.New("cannot read the output")
	_, err := open(t, t.TempDir()).SaveLog(adapter.RunSpec{}, func(io.Writer) error { return problem })
	if !errors.Is(err, problem) {
		t.Errorf("error = %v, want %v", err, problem)
	}
}

func TestOpenFolderThatCannotBeCreated(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenFolder(filepath.Join(file, "reports")); err == nil {
		t.Error("got no error for a folder inside a file")
	}
}
