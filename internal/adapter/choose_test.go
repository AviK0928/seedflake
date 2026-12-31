package adapter

import (
	"strings"
	"testing"
)

// fake is an adapter that only has a name and a fixed answer to Detect.
type fake struct {
	Adapter
	name    string
	detects bool
}

func (f fake) Name() string       { return f.name }
func (f fake) Detect(string) bool { return f.detects }

func TestDetect(t *testing.T) {
	tests := []struct {
		name     string
		adapters []Adapter
		want     string
		wantErr  string
	}{
		{"one match", []Adapter{fake{name: "go"}, fake{name: "java", detects: true}}, "java", ""},
		{"no match", []Adapter{fake{name: "go"}, fake{name: "java"}}, "", "looked for: go, java"},
		{"two matches", []Adapter{fake{name: "go", detects: true}, fake{name: "java", detects: true}}, "", "--lang: go, java"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Detect(tt.adapters, "dir")
			checkChoice(t, got, err, tt.want, tt.wantErr)
		})
	}
}

func TestFind(t *testing.T) {
	adapters := []Adapter{fake{name: "go"}}

	got, err := Find(adapters, "go")
	checkChoice(t, got, err, "go", "")

	got, err = Find(adapters, "java")
	checkChoice(t, got, err, "", "java projects are not supported yet, only: go")
}

func checkChoice(t *testing.T, got Adapter, err error, want, wantErr string) {
	t.Helper()
	if wantErr != "" {
		if err == nil || !strings.Contains(err.Error(), wantErr) {
			t.Errorf("error = %v, want it to contain %q", err, wantErr)
		}
		return
	}
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.Name() != want {
		t.Errorf("got adapter %q, want %q", got.Name(), want)
	}
}
