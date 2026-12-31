// Package panics has a subtest that panics.
package panics

import "testing"

func TestTable(t *testing.T) {
	t.Run("nil map", func(t *testing.T) {
		var ages map[string]int
		ages["ana"] = 30
	})
}
