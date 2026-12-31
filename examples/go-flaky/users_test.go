package users

import (
	"flag"
	"strconv"
	"testing"
)

// currentSeed returns the number that go test was given in -shuffle. It returns
// false when there is none, as in a plain "go test".
//
// Reading the seed makes the flaky tests here repeatable: the same seed always
// gives the same result.
func currentSeed() (int64, bool) {
	seed, err := strconv.ParseInt(flag.Lookup("test.shuffle").Value.String(), 10, 64)
	return seed, err == nil
}

// Stable: always passes.
func TestIsAdult(t *testing.T) {
	tests := []struct {
		name string
		age  int
		want bool
	}{
		{"child", 10, false},
		{"just turned 18", 18, true},
		{"older", 40, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsAdult(tt.age); got != tt.want {
				t.Errorf("IsAdult(%d) = %t, want %t", tt.age, got, tt.want)
			}
		})
	}
}

// Stable, but it leaves a user behind in the shared registry.
func TestRegister(t *testing.T) {
	before := Count()
	Register("ana")
	if got := Count(); got != before+1 {
		t.Errorf("Count() = %d, want %d", got, before+1)
	}
}

// Flaky because of order: fails whenever TestRegister runs before it.
func TestRegistryStartsEmpty(t *testing.T) {
	if got := Count(); got != 0 {
		t.Errorf("Count() = %d, want 0", got)
	}
}

// Flaky: fails for one seed in four, whatever the order.
func TestSometimesSlow(t *testing.T) {
	if seed, ok := currentSeed(); ok && seed%4 == 0 {
		t.Error("simulated timeout: seed is divisible by 4")
	}
}

// Failing: never passes.
func TestAlwaysFails(t *testing.T) {
	t.Error("this test fails on purpose")
}

// Skipped: never runs.
func TestNeedsNetwork(t *testing.T) {
	t.Skip("needs a network")
}
