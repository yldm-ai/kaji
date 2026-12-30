//go:build !js

package metadata

import (
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func BenchmarkCleanSuggestedReplies(b *testing.B) {
	inputs := []string{
		"1. Run the tests.",
		"“run the tests”",
		"- Update the config and re-run.",
		"• Explain the root cause",
		"2) Open a pull request",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		got := cleanSuggestedReplies(inputs)
		if len(got) == 0 {
			b.Fatal("empty")
		}
	}
}

func TestPass8CleanSuggestedRepliesParity(t *testing.T) {
	refMark := regexp.MustCompile(`^(?:[-*•>]|\d{1,2}[.)、]) *`)
	refClean := func(list []string) []string {
		var out []string
		seen := map[string]bool{}
		for _, reply := range list {
			reply = refMark.ReplaceAllString(collapseSpaces(reply), "")
			reply = strings.TrimSpace(strings.Trim(reply, "\"'`“”‘’「」『』"))
			if !strings.HasSuffix(reply, "..") {
				reply = strings.TrimRight(reply, ".。")
			}
			key := strings.ToLower(reply)
			if reply == "" || seen[key] || utf8.RuneCountInString(reply) > maxSuggestedReplyChars {
				continue
			}
			seen[key] = true
			if out = append(out, reply); len(out) == protocol.MaxSuggestedReplies {
				break
			}
		}
		return out
	}

	cases := [][]string{
		nil,
		{},
		{"1. Run the\n tests.", "“run the tests”", "- 改成用环境变量配置。", "", strings.Repeat("a", maxSuggestedReplyChars+1), "Wait...", "Commit it"},
		{"* bullet", "•  unicode bullet", "> quote", "12) numbered", "9、中文编号", "123. keep three digits", "3 retries are enough"},
		{"「日本語の提案。」", "  `plain`  ", "DUPLICATE", "duplicate", "Next.."},
	}
	for _, tc := range cases {
		got := cleanSuggestedReplies(tc)
		want := refClean(tc)
		if !slices.Equal(got, want) {
			t.Fatalf("cleanSuggestedReplies(%q) = %q, want %q", tc, got, want)
		}
	}
}
