package report

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/AviK0928/seedflake/internal/adapter"
)

const (
	jsonFile     = "report.json"
	markdownFile = "report.md"
	logFolder    = "logs"
	logPattern   = "run-*-seed-*.log"

	// maxLog is the most that is kept of one run's log.
	maxLog = 10 << 20
)

// gitignore lists exactly what seedflake writes. Ignoring everything with "*"
// would hide the user's own files if they choose a folder that has some.
const gitignore = `# Written by seedflake, so that its reports are not committed by accident.
/.gitignore
/` + jsonFile + `
/` + markdownFile + `
/` + logFolder + `/` + logPattern + `
`

// Folder is the folder that holds the reports and logs of one use of seedflake.
type Folder struct {
	path string
}

// OpenFolder creates the folder if needed, and removes the reports and logs of
// an earlier use. Call it before the runs, so that a folder that cannot be
// written to is noticed at the start and not after an hour of testing.
func OpenFolder(path string) (*Folder, error) {
	if err := os.MkdirAll(path, 0o755); err != nil {
		return nil, fmt.Errorf("create report folder: %w", err)
	}
	if err := writeGitignore(filepath.Join(path, ".gitignore")); err != nil {
		return nil, fmt.Errorf("prepare report folder: %w", err)
	}
	if err := removeOld(path); err != nil {
		return nil, fmt.Errorf("remove old report: %w", err)
	}
	return &Folder{path: path}, nil
}

// removeOld deletes the files of an earlier use and nothing else.
func removeOld(path string) error {
	old := []string{filepath.Join(path, jsonFile), filepath.Join(path, markdownFile)}
	logs, err := os.ReadDir(filepath.Join(path, logFolder))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	for _, entry := range logs {
		if ours, _ := filepath.Match(logPattern, entry.Name()); ours {
			old = append(old, filepath.Join(path, logFolder, entry.Name()))
		}
	}
	for _, file := range old {
		if err := os.Remove(file); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

// writeGitignore creates the file, unless there already is one.
func writeGitignore(path string) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if errors.Is(err, fs.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = file.WriteString(gitignore)
	return errors.Join(err, file.Close())
}

// SaveLog creates the log file of one run, with the text that write produces.
// It returns the file's path inside the folder. Several goroutines may call it
// at once for different runs.
func (f *Folder) SaveLog(run adapter.RunSpec, write func(io.Writer) error) (string, error) {
	if err := os.MkdirAll(filepath.Join(f.path, logFolder), 0o755); err != nil {
		return "", err
	}
	name := filepath.Join(logFolder, fmt.Sprintf("run-%03d-seed-%d.log", run.Index+1, run.Seed))
	file, err := os.Create(filepath.Join(f.path, name))
	if err != nil {
		return "", err
	}
	buffer := bufio.NewWriter(file)
	err = write(&limitedWriter{w: buffer, room: maxLog})
	if errors.Is(err, errFull) {
		_, err = fmt.Fprintf(buffer, "\n(seedflake cut the log here, after %d MB)\n", maxLog>>20)
	}
	return name, errors.Join(err, buffer.Flush(), file.Close())
}

// Write saves the report as JSON and as Markdown.
func (f *Folder) Write(r Report) error {
	return errors.Join(
		f.writeFile(jsonFile, r, JSON),
		f.writeFile(markdownFile, r, Markdown),
	)
}

func (f *Folder) writeFile(name string, r Report, format func(io.Writer, Report) error) error {
	file, err := os.Create(filepath.Join(f.path, name))
	if err != nil {
		return fmt.Errorf("write report: %w", err)
	}
	if err := errors.Join(format(file, r), file.Close()); err != nil {
		return fmt.Errorf("write %s: %w", name, err)
	}
	return nil
}

var errFull = errors.New("limit reached")

// limitedWriter passes on the first room bytes and then fails with errFull.
type limitedWriter struct {
	w    io.Writer
	room int
}

func (l *limitedWriter) Write(p []byte) (int, error) {
	if len(p) > l.room {
		n, err := l.w.Write(p[:l.room])
		l.room = 0
		return n, errors.Join(err, errFull)
	}
	l.room -= len(p)
	return l.w.Write(p)
}
