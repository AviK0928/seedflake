// Package mixed has one test for every ordinary outcome.
package mixed

import "testing"

func TestPass(t *testing.T) {}

func TestFail(t *testing.T) {
	t.Log("a log line that is not the reason")
	t.Error("wrong total")
}

func TestSkip(t *testing.T) {
	t.Skip("not today")
}

func TestParent(t *testing.T) {
	t.Run("good", func(t *testing.T) {})
	t.Run("bad", func(t *testing.T) { t.Error("bad subtest") })
}
