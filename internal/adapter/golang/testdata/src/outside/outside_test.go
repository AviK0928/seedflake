// Package outside fails in its shared setup, before any test starts.
package outside

import (
	"fmt"
	"os"
	"testing"
)

func TestMain(m *testing.M) {
	fmt.Println("cannot reach the database")
	os.Exit(1)
}

func TestNeverRuns(t *testing.T) {}
