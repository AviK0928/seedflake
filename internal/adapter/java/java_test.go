package java

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/AviK0928/seedflake/internal/adapter"
)

func TestDetect(t *testing.T) {
	dir := t.TempDir()
	if (Adapter{}).Detect(dir) {
		t.Error("detected a Java project in an empty folder")
	}
	write(t, filepath.Join(dir, "pom.xml"), "<project/>")
	if !(Adapter{}).Detect(dir) {
		t.Error("did not detect a folder with a pom.xml")
	}
}

func TestCommand(t *testing.T) {
	const ourTimeout = "-Djunit.jupiter.execution.timeout.default=300s"
	order := []string{
		"-Djunit.jupiter.testmethod.order.default=org.junit.jupiter.api.MethodOrderer$Random",
		"-Djunit.jupiter.testclass.order.default=org.junit.jupiter.api.ClassOrderer$Random",
		"-Djunit.jupiter.execution.order.random.seed=42",
	}
	tests := []struct {
		name     string
		files    map[string]string
		target   string
		wantPath string
		wantEnd  []string // the last arguments
	}{
		{"whole suite", nil, "", "mvn", append(slices.Clone(order), ourTimeout, "test")},
		{"target", nil, "verify -pl core", "mvn", append(slices.Clone(order), ourTimeout, "verify", "-pl", "core")},
		{"wrapper", map[string]string{"mvnw": ""}, "", "sh", append(slices.Clone(order), ourTimeout, "test")},
		{"project with its own time limit",
			map[string]string{"src/test/resources/junit-platform.properties": "junit.jupiter.execution.timeout.default = 5 s\n"},
			"", "mvn", append(slices.Clone(order), "test")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			for name, content := range tt.files {
				write(t, filepath.Join(dir, name), content)
			}
			got, err := Adapter{}.Command(adapter.RunSpec{Workspace: dir, Seed: 42, Target: tt.target, Timeout: 10 * time.Minute})
			if err != nil {
				t.Fatal(err)
			}
			if got.Path != tt.wantPath || got.Dir != dir {
				t.Errorf("Path = %q, Dir = %q, want %q, %q", got.Path, got.Dir, tt.wantPath, dir)
			}
			if end := got.Args[max(0, len(got.Args)-len(tt.wantEnd)):]; !slices.Equal(end, tt.wantEnd) {
				t.Errorf("last arguments = %q\nwant %q", end, tt.wantEnd)
			}
			if (tt.wantPath == "sh") != (got.Args[0] == "./mvnw") {
				t.Errorf("first argument = %q", got.Args[0])
			}
			if !slices.Contains(got.Args, "-Dmaven.test.failure.ignore=true") {
				t.Errorf("a failing module would stop the others: %q", got.Args)
			}
		})
	}
}

func TestPrepareRemovesOldReportsOnly(t *testing.T) {
	dir := t.TempDir()
	old := []string{"target/surefire-reports/TEST-A.xml", "core/target/failsafe-reports/TEST-B.xml"}
	keep := []string{"target/test-classes/TEST-data.xml", "target/classes/A.class", "src/test/resources/target/TEST-data.xml"}
	for _, name := range slices.Concat([]string{"pom.xml", "core/pom.xml"}, old, keep) {
		write(t, filepath.Join(dir, name), "")
	}
	if err := (Adapter{}).Prepare(adapter.RunSpec{Workspace: dir}); err != nil {
		t.Fatal(err)
	}
	for _, name := range old {
		if isFile(filepath.Join(dir, name)) {
			t.Errorf("%s is still there", name)
		}
	}
	for _, name := range keep {
		if !isFile(filepath.Join(dir, name)) {
			t.Errorf("%s was removed", name)
		}
	}
}

func TestOrderNotes(t *testing.T) {
	tests := []struct {
		name    string
		file    string
		content string
		jupiter string
		want    string // the start of the only note; empty means no notes
	}{
		{"JUnit 5", "ATest.java", "import org.junit.jupiter.api.Test;\nimport static org.junit.Assert.assertEquals;\n", "5.13.4", ""},
		{"JUnit 4", "ATest.java", "import org.junit.Test;\n", "", "The JUnit 4 tests were not shuffled"},
		{"JUnit 4 in Kotlin", "ATest.kt", "import org.junit.Test\n", "6.1.3", "The JUnit 4 tests were not shuffled"},
		{"JUnit 3 style", "ATest.java", "import junit.framework.TestCase;\n", "", "The JUnit 4 tests were not shuffled"},
		{"TestNG", "ATest.java", "import org.testng.annotations.Test;\n", "", "The TestNG tests were not shuffled"},
		{"old JUnit 5", "ATest.java", "import org.junit.jupiter.api.Test;\n", "5.6.2", "The tests were not shuffled. That needs JUnit 5.7"},
		{"parallel", "junit-platform.properties", "junit.jupiter.execution.parallel.enabled=true\n", "6.1.3", "This project lets JUnit run tests in parallel"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			write(t, filepath.Join(dir, "src/test", tt.file), tt.content)
			notes, err := orderNotes(dir, tt.jupiter)
			if err != nil {
				t.Fatal(err)
			}
			if tt.want == "" && len(notes) == 0 {
				return
			}
			if len(notes) != 1 || tt.want == "" || !strings.HasPrefix(notes[0], tt.want) {
				t.Errorf("notes = %q, want %q", notes, tt.want)
			}
		})
	}
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
