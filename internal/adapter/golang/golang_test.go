package golang

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/AviK0928/seedflake/internal/adapter"
)

func TestDetect(t *testing.T) {
	dir := t.TempDir()
	if (Adapter{}).Detect(dir) {
		t.Error("detected a Go project in an empty folder")
	}
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !(Adapter{}).Detect(dir) {
		t.Error("did not detect a folder with a go.mod")
	}
}

func TestCommand(t *testing.T) {
	flags := []string{"test", "-json", "-count=1", "-shuffle=42", "-timeout=1m30s"}
	tests := []struct {
		name   string
		target string
		want   []string // the arguments after flags
	}{
		{"whole suite", "", []string{"./..."}},
		{"one package", "./cart", []string{"./cart"}},
		{"two packages", "./cart ./users", []string{"./cart", "./users"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			run := adapter.RunSpec{Workspace: "/work", Seed: 42, Timeout: 90 * time.Second, Target: tt.target}
			got, err := Adapter{}.Command(run)
			if err != nil {
				t.Fatal(err)
			}
			if got.Path != "go" || got.Dir != "/work" {
				t.Errorf("Path = %q, Dir = %q, want go, /work", got.Path, got.Dir)
			}
			if want := slices.Concat(flags, tt.want); !slices.Equal(got.Args, want) {
				t.Errorf("Args = %q\nwant   %q", got.Args, want)
			}
		})
	}
}
