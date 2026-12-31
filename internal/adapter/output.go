package adapter

import (
	"bufio"
	"errors"
	"io"
	"io/fs"
	"os"
	"strings"
)

// CopyLog copies the file at path to w, if it exists. Paths in the copy of the
// project are changed to the user's own.
func CopyLog(w io.Writer, path string, run RunSpec) error {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()

	reader := bufio.NewReader(f)
	for {
		line, readErr := reader.ReadString('\n')
		if _, err := io.WriteString(w, strings.ReplaceAll(line, run.Workspace, run.ProjectDir)); err != nil {
			return err
		}
		if errors.Is(readErr, io.EOF) {
			return nil
		}
		if readErr != nil {
			return readErr
		}
	}
}
