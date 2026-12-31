// Package workspace makes temporary copies of a project, so that tests never
// run in the user's own folder and workers never share one.
package workspace

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// Set is a group of copies of one project, all inside one temporary folder.
type Set struct {
	// Copies holds the absolute path of each copy, one per worker.
	Copies []string

	root string // the temporary folder that holds everything
}

// Create makes n copies of the project in projectDir. It leaves out version
// control data, virtual environments, caches, build output, and the paths in
// skip. If it fails or ctx is cancelled, it removes what it had made.
//
// All the copies are made before any test runs, so every run tests the same
// code even if the user edits the project meanwhile.
func Create(ctx context.Context, projectDir string, n int, skip ...string) (*Set, error) {
	root, err := os.MkdirTemp("", "seedflake-")
	if err != nil {
		return nil, fmt.Errorf("create temporary folder: %w", err)
	}
	set := &Set{root: root}
	if err := set.fill(ctx, projectDir, n, skip); err != nil {
		return nil, errors.Join(fmt.Errorf("copy project: %w", err), set.Remove())
	}
	return set, nil
}

func (s *Set) fill(ctx context.Context, projectDir string, n int, skip []string) error {
	// On macOS the temporary folder is reached through a symlink. Tests that
	// compare paths can fail in such a folder, so use its real path.
	root, err := filepath.EvalSymlinks(s.root)
	if err != nil {
		return err
	}
	realProject, err := filepath.EvalSymlinks(projectDir)
	if err != nil {
		return err
	}
	info, err := os.Stat(projectDir)
	if err != nil {
		return err
	}
	for i := range n {
		// Keep the project's folder name, because some tests look at it.
		dst := filepath.Join(root, "worker-"+strconv.Itoa(i+1), filepath.Base(projectDir))
		if err := os.Mkdir(filepath.Dir(dst), 0o700); err != nil {
			return err
		}
		c := copier{
			ctx:         ctx,
			project:     projectDir,
			realProject: realProject,
			dst:         dst,
			// The temporary folder can be inside the project. Without this, the
			// copy would try to copy itself, for ever.
			skip: append([]string{s.root, root}, skip...),
		}
		if err := c.copyDir(projectDir, dst, info.Mode()); err != nil {
			return err
		}
		s.Copies = append(s.Copies, dst)
	}
	return nil
}

// RunDir creates and returns an empty folder for the files of one run. The
// caller may remove it early; Remove deletes it in any case.
func (s *Set) RunDir(index int) (string, error) {
	dir := filepath.Join(s.root, "runs", strconv.Itoa(index))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("create run folder: %w", err)
	}
	return dir, nil
}

// Remove deletes the copies and everything else in the temporary folder. No run
// may still be using them.
func (s *Set) Remove() error {
	if os.RemoveAll(s.root) == nil {
		return nil
	}
	// Files in a read-only folder cannot be deleted, and we copy permissions,
	// so a project can contain one. Make every folder writable and try again.
	_ = filepath.WalkDir(s.root, func(path string, entry fs.DirEntry, _ error) error {
		if entry != nil && entry.IsDir() {
			_ = os.Chmod(path, 0o700)
		}
		return nil
	})
	if err := os.RemoveAll(s.root); err != nil {
		return fmt.Errorf("remove temporary folder: %w", err)
	}
	return nil
}

// copier makes one copy of a project.
type copier struct {
	ctx         context.Context
	project     string // the project, as the user named it
	realProject string // the same folder with symlinks resolved
	dst         string // the copy
	skip        []string
}

// copyDir copies the folder src to dst, which must not exist yet.
func (c *copier) copyDir(src, dst string, mode fs.FileMode) error {
	if err := c.ctx.Err(); err != nil {
		return err
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	if err := os.Mkdir(dst, 0o700); err != nil {
		return err
	}
	beside := hasBuildFile(entries)
	for _, entry := range entries {
		from, to := filepath.Join(src, entry.Name()), filepath.Join(dst, entry.Name())
		if c.skips(from, entry, beside) {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		switch {
		case info.IsDir():
			err = c.copyDir(from, to, info.Mode())
		case info.Mode().IsRegular():
			err = copyFile(from, to, info.Mode())
		case info.Mode()&fs.ModeSymlink != 0:
			err = c.copyLink(from, to)
		}
		// Anything else is a socket, a named pipe or a device. Those cannot be
		// copied, and opening a named pipe could block for ever.
		if err != nil {
			return err
		}
	}
	// Set the real permissions last: the folder may be read-only.
	return os.Chmod(dst, mode.Perm())
}

// skips reports whether to leave out the entry at path. buildFile says whether
// a Maven or Gradle build file sits beside it.
func (c *copier) skips(path string, entry fs.DirEntry, buildFile bool) bool {
	if slices.Contains(c.skip, path) {
		return true
	}
	if entry.Name() == ".git" {
		return true // a folder, or a file in a worktree or submodule
	}
	if !entry.IsDir() {
		return false
	}
	switch entry.Name() {
	case ".hg", ".svn",
		"__pycache__", ".pytest_cache", ".mypy_cache", ".ruff_cache", ".tox", ".nox",
		".gradle":
		return true
	case "build", "target":
		return buildFile // otherwise it can be a normal source folder
	}
	// Every Python virtual environment has this file, whatever its folder is
	// called.
	_, err := os.Stat(filepath.Join(path, "pyvenv.cfg"))
	return err == nil
}

// hasBuildFile reports whether a folder contains a Maven or Gradle build file.
func hasBuildFile(entries []fs.DirEntry) bool {
	return slices.ContainsFunc(entries, func(entry fs.DirEntry) bool {
		switch entry.Name() {
		case "pom.xml", "build.gradle", "build.gradle.kts", "settings.gradle", "settings.gradle.kts":
			return true
		}
		return false
	})
}

func copyFile(src, dst string, mode fs.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	// Not the mode given to OpenFile, because the umask would change that.
	return errors.Join(err, out.Chmod(mode.Perm()), out.Close())
}

// copyLink copies a symlink so that it means the same thing in the copy: a link
// to something in the project leads to the copy's version, and a link to
// something outside still leads there.
func (c *copier) copyLink(src, dst string) error {
	target, err := os.Readlink(src)
	if err != nil {
		return err
	}
	if filepath.IsAbs(target) {
		for _, project := range []string{c.project, c.realProject} {
			if rel, ok := inside(project, target); ok {
				target = filepath.Join(c.dst, rel)
				break
			}
		}
	} else if full := filepath.Join(filepath.Dir(src), target); !isInside(c.project, full) {
		target = full
	}
	return os.Symlink(target, dst)
}

// inside returns path relative to dir, and whether path is dir or below it.
func inside(dir, path string) (string, bool) {
	rel, err := filepath.Rel(dir, path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, "../") {
		return "", false
	}
	return rel, true
}

func isInside(dir, path string) bool {
	_, ok := inside(dir, path)
	return ok
}
