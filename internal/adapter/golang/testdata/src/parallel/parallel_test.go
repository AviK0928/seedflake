// Package parallel ends the test process while two tests are running, so
// neither can be blamed.
package parallel

import (
	"os"
	"testing"
	"time"
)

func TestInnocent(t *testing.T) {
	t.Parallel()
	time.Sleep(time.Minute)
}

func TestGuilty(t *testing.T) {
	t.Parallel()
	time.Sleep(200 * time.Millisecond)
	os.Exit(1)
}
