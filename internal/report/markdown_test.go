package report

import (
	"bytes"
	"strings"
	"testing"

	"github.com/AviK0928/seedflake/internal/analyze"
)

func markdown(t *testing.T, r Report) string {
	t.Helper()
	var b bytes.Buffer
	if err := Markdown(&b, r); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func checkContains(t *testing.T, got string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(got, want) {
			t.Errorf("output does not contain %q:\n%s", want, got)
		}
	}
}

func TestMarkdown(t *testing.T) {
	r := sampleReport()
	r.Interrupted = true
	r.Runs = 50
	checkContains(t, markdown(t, r),
		"## seedflake: 1 flaky test in 20 runs\n",
		"**Interrupted** after 20 of 50 runs.\n",
		"| 1 | 1 | 2 | 1 |\n",
		"| <code>shop TestCart</code> | 26% | 12% to 49% | 5 of 19 | 103 |\n",
		"| 5 | <code>cart&#95;test.go:9: took &lt;n&gt;ms</code> |\n",
		"```sh\nseedflake run --workers 1 --runs 1 --seed 103\n```\n",
		"```text\noutput of TestCart\n```\n",
		"### Failing every time\n",
		"| 7 | 106 | build failed: shop |\n",
		"| 9 | 108 | stopped at the time limit |\n",
		"### Stable tests\n",
		"**Note:** JUnit 4 tests were not shuffled\n",
		"| Base seed | <code>100</code> |\n",
	)
}

func TestMarkdownWhenTheFirstRunIsBroken(t *testing.T) {
	checkContains(t, markdown(t, neverWorkedReport()),
		"## seedflake: the first run did not work\n",
		"The reason: build failed: shop\n",
		"```text\na.go:1: undefined: x\n```\n",
		"temporary copy",
	)
}

func TestMarkdownStaysSmall(t *testing.T) {
	r := sampleReport()
	cart := r.Summary.With(analyze.Flaky)[0]
	cart.FirstOutput = strings.Repeat("a long line of output\n", 5000)
	r.Summary.Tests = nil
	for range 1000 {
		r.Summary.Tests = append(r.Summary.Tests, cart)
	}
	got := markdown(t, r)
	if len(got) > 1<<20 {
		t.Errorf("report is %d bytes, and GitHub accepts at most 1 MB", len(got))
	}
	checkContains(t, got, "And 950 more, listed in report.json.")
}

func TestEscape(t *testing.T) {
	tests := []struct{ text, want string }{
		{"plain text", "plain text"},
		{"a|b", "a&#124;b"},
		{"</code><script>", "&lt;/code&gt;&lt;script&gt;"},
		{"__init__ *x* `y`", "&#95;&#95;init&#95;&#95; &#42;x&#42; &#96;y&#96;"},
		{"[link](http://x)", "&#91;link&#93;(http://x)"},
		{"two\nlines", "two lines"},
	}
	for _, tt := range tests {
		if got := escape(tt.text); got != tt.want {
			t.Errorf("escape(%q) = %q, want %q", tt.text, got, tt.want)
		}
	}
}

func TestBlockCannotBeEndedByItsText(t *testing.T) {
	if got, want := block("text", "a\n```\nb"), "````text\na\n```\nb\n````\n\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
