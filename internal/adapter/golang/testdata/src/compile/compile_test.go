// Package compile does not compile, on purpose.
package compile

import "testing"

func TestNeverRuns(t *testing.T) {
	var total int = "ten"
	t.Log(total)
}
