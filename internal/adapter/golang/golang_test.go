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
	flags := []string{"test", "-json", "-count=1", "-shuffle=42", "-timeout=1m21s"}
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
			run := adapter.RunSpec{Workspace: "/work", ScratchDir: "/scratch", Seed: 42, Timeout: 90 * time.Second, Target: tt.target}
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
			if want := []string{"GOTMPDIR=/scratch"}; !slices.Equal(got.Env, want) {
				t.Errorf("Env = %q, want %q", got.Env, want)
			}
		})
	}
}

func TestPackageTimeout(t *testing.T) {
	tests := []struct{ run, want time.Duration }{
		{10 * time.Minute, 9*time.Minute + 30*time.Second},
		{10 * time.Second, 9 * time.Second},
	}
	for _, tt := range tests {
		if got := packageTimeout(tt.run); got != tt.want {
			t.Errorf("packageTimeout(%s) = %s, want %s", tt.run, got, tt.want)
		}
	}
}
