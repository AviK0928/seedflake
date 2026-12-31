package analyze

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
)

// MessageGroup is a set of failure messages that differ only in details such as
// numbers and times.
type MessageGroup struct {
	Pattern string // the message with those details replaced by placeholders
	Example string // the first message in the group, unchanged
	Count   int    // how many failures had a message in this group

	varied bool // the messages were not all the same
}

// Text returns the best single line to show for the group: the message itself
// if it was always the same, and otherwise the pattern.
func (g MessageGroup) Text() string {
	if g.varied {
		return g.Pattern
	}
	return g.Example
}

// details matches the parts of a message that can change from run to run. At
// each position the first alternative that matches wins, so the order matters: a
// date must be tried before a plain number.
var details = regexp.MustCompile(strings.Join([]string{
	// A place in the code, such as cart_test.go:42. It does not change between
	// runs and tells different failures apart, so it is kept.
	`(?P<keep>[\w-]+\.[A-Za-z]\w*:\d+)`,
	// 2026-12-31T15:04:05.123Z, 2026/12/31 15:04:05, 2026-12-31 or 15:04:05.
	`(?P<time>\b\d{4}[-/]\d\d[-/]\d\d(?:[T ]\d\d:\d\d:\d\d(?:[.,]\d+)?(?:Z|[+-]\d\d:?\d\d)?)?|\b\d\d:\d\d:\d\d(?:[.,]\d+)?)`,
	`(?P<id>\b[0-9a-fA-F]{8}(?:-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}\b)`,
	`(?P<addr>\b0x[0-9a-fA-F]+)`,
	// Only at the start of a word, so that int64 and utf8 stay as they are.
	`(?P<n>\b\d+(?:\.\d+)?)`,
}, "|"))

// normalize replaces the changing parts of a message with placeholders, such as
// <n> for a number.
func normalize(message string) string {
	var b strings.Builder
	end := 0
	for _, match := range details.FindAllStringSubmatchIndex(message, -1) {
		b.WriteString(message[end:match[0]])
		end = match[1]
		for i, name := range details.SubexpNames() {
			if name == "" || match[2*i] < 0 {
				continue
			}
			if name == "keep" {
				b.WriteString(message[match[0]:match[1]])
			} else {
				b.WriteString("<" + name + ">")
			}
		}
	}
	b.WriteString(message[end:])
	return b.String()
}

// addMessage adds one failure's message to groups.
func addMessage(groups []MessageGroup, message string) []MessageGroup {
	pattern := normalize(message)
	for i := range groups {
		if g := &groups[i]; g.Pattern == pattern {
			g.Count++
			g.varied = g.varied || message != g.Example
			return groups
		}
	}
	return append(groups, MessageGroup{Pattern: pattern, Example: message, Count: 1})
}

// sortMessages puts the most common group first. Groups of equal size stay in
// the order they were first seen.
func sortMessages(groups []MessageGroup) {
	slices.SortStableFunc(groups, func(a, b MessageGroup) int {
		return cmp.Compare(b.Count, a.Count)
	})
}
