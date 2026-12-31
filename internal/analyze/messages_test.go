package analyze

import (
	"slices"
	"testing"
)

func TestNormalize(t *testing.T) {
	tests := []struct{ message, want string }{
		{"cart is empty", "cart is empty"},
		{"got 41 items, want 42", "got <n> items, want <n>"},
		{"took 1.25s", "took <n>s"},
		{"cart_test.go:42: got 3", "cart_test.go:42: got <n>"},
		{"test_cart.py:7: AssertionError: 3 != 4", "test_cart.py:7: AssertionError: <n> != <n>"},
		{"CartTest.java:12", "CartTest.java:12"},
		{"nil pointer at 0xc00012a0f0", "nil pointer at <addr>"},
		{"dial tcp 127.0.0.1:54321: refused", "dial tcp <n>.<n>:<n>: refused"},
		{"dial tcp localhost:54321: refused", "dial tcp localhost:<n>: refused"},
		{"expired at 2026-12-31T15:04:05.123Z", "expired at <time>"},
		{"expired at 2026-12-31T15:04:05+05:30, now", "expired at <time>, now"},
		{"2026/12/31 15:04:05 connection lost", "<time> connection lost"},
		{"due 2026-12-31", "due <time>"},
		{"at 15:04:05.000123", "at <time>"},
		{"order 3f2504e0-4f89-11d3-9a0c-0305e82c3301 not found", "order <id> not found"},
		{"want int64, got utf8", "want int64, got utf8"},
		{"größe 5 ≠ 6", "größe <n> ≠ <n>"},
		{"", ""},
	}
	for _, tt := range tests {
		if got := normalize(tt.message); got != tt.want {
			t.Errorf("normalize(%q)\n got %q\nwant %q", tt.message, got, tt.want)
		}
	}
}

func TestMessageGroups(t *testing.T) {
	var groups []MessageGroup
	for _, message := range []string{
		"no route to host",
		"timed out after 31ms",
		"timed out after 58ms",
		"a.go:5: got 1, want 0",
		"timed out after 31ms",
		"a.go:5: got 1, want 0",
		"a.go:9: got 1, want 0", // another line, so another failure
	} {
		groups = addMessage(groups, message)
	}
	sortMessages(groups)

	type shown struct {
		text  string
		count int
	}
	var got []shown
	for _, g := range groups {
		got = append(got, shown{g.Text(), g.Count})
	}
	want := []shown{
		{"timed out after <n>ms", 3},
		{"a.go:5: got 1, want 0", 2}, // always the same, so shown as it was
		{"no route to host", 1},
		{"a.go:9: got 1, want 0", 1},
	}
	if !slices.Equal(got, want) {
		t.Errorf("got  %v\nwant %v", got, want)
	}
	if groups[0].Example != "timed out after 31ms" {
		t.Errorf("Example = %q, want the first message", groups[0].Example)
	}
}
