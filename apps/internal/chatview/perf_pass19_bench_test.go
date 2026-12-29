package chatview

import (
	"strings"
	"testing"
	"unicode"
)

func BenchmarkSpoken_MarkdownReply(b *testing.B) {
	md := strings.Repeat(`## Summary of Changes

The build and test suite completed cleanly across all packages. We updated the scheduler, fixed the cache invalidation bug, and verified the API contract in `+"`state.go`"+`.

- Removed redundant map allocations during workspace ranking.
- Kept existing tie-breaking order across remote and local hosts.
- Verified zero regressions under interleaved benchmarks.

| Package | Status | Notes |
| --- | --- | --- |
| state | pass | 0 errors |
| chatview | pass | clean |

`, 4)
	b.ReportAllocs()
	b.ResetTimer()
	var sink []string
	for range b.N {
		sink = Spoken(md)
	}
	if len(sink) == 0 {
		b.Fatal("expected spoken parts")
	}
}

func TestCleanSpokenLineEquivalence(t *testing.T) {
	cases := []string{
		"",
		"   ",
		"Plain clean ASCII sentence.",
		"  Leading and   multiple\tspaces\nhere  ",
		"Pipe | tilde ~ caret ^ backtick ` symbols +=<>%&@#$",
		"Link https://example.com/a/b?x=1 and more",
		"Emoji ✅ and arrow → and ZWJ 👨‍👩‍👧‍👦 text",
		"日本語テストと English 123",
		"--- *** ||| ~~~",
	}
	for _, c := range cases {
		got, gotOK := cleanSpokenLine(c)
		want := strings.Join(strings.Fields(strings.Map(audible, webAddress.ReplaceAllString(c, " "))), " ")
		wantOK := strings.IndexFunc(want, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) }) >= 0
		if gotOK != wantOK || (gotOK && got != want) {
			t.Errorf("cleanSpokenLine(%q) = (%q, %v), want (%q, %v)", c, got, gotOK, want, wantOK)
		}
	}
}
