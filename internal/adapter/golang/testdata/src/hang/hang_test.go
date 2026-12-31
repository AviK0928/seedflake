// Package hang has a subtest that never finishes.
package hang

import "testing"

func TestQuick(t *testing.T) {}

func TestHang(t *testing.T) {
	t.Run("forever", func(t *testing.T) { select {} })
}

// Go runs parallel tests after the others, so this one never gets its turn.
func TestWaiting(t *testing.T) {
	t.Parallel()
}
