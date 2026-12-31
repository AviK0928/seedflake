// Package crash has a test that ends the whole test process.
package crash

import (
	"os"
	"testing"
)

func TestExit(t *testing.T) {
	os.Exit(1)
}
