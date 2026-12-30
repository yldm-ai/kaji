//go:build !js

package chatapp

import (
	"strings"
	"testing"

	"github.com/go-telegram/bot/models"
	"github.com/yuin/goldmark/text"
)

func BenchmarkPass10DiscordMarkdown_NoTableOrH4(b *testing.B) {
	answer := "# Build Summary\n\nAll tests passed on **main** with zero warnings.\n\n- Ran `go test ./...`\n- Checked `go vet ./...`\n- Deployed to staging\n"
	b.SetBytes(int64(len(answer)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out := discordMarkdown(answer)
		if len(out) != len(answer) {
			b.Fatalf("unexpected len: %d", len(out))
		}
	}
}

func BenchmarkPass10DiscordMarkdown_WithTableAndH4(b *testing.B) {
	answer := "#### Benchmark Results\n\n| Target | Before | After | Speedup |\n|---|--:|--:|--:|\n| `discordMarkdown` | 18.2 us | 0.1 us | 180x |\n| `telegramBlocks` | 24.5 us | 0.2 us | 120x |\n| `textColumns` | 12.1 us | 3.4 us | 3.5x |\n\n##### Notes\n\nAll parity checks passed.\n"
	b.SetBytes(int64(len(answer)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out := discordMarkdown(answer)
		if !strings.Contains(out, "### Benchmark Results") {
			b.Fatalf("unexpected output: %q", out)
		}
	}
}

func BenchmarkPass10TelegramBlocks_PlainText(b *testing.B) {
	answer := "All 42 unit tests passed cleanly in 1.2s. The staging deployment finished and health checks are green."
	b.SetBytes(int64(len(answer)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if got := telegramBlocks(answer); got != nil {
			b.Fatalf("expected nil, got %d blocks", len(got))
		}
	}
}

func BenchmarkPass10TelegramBlocks_Formatted(b *testing.B) {
	answer := "### Deployment Status\n\nFinished rolling out **v0.2.1** with *zero* downtime and ~~old flags~~ removed. See [release notes](https://example.com/releases/v0.2.1) and `kaji status`.\n\n| Service | State | Latency |\n|---|---|--:|\n| daemon | ready | 12ms |\n| relay | ready | 8ms |\n\n```go\nfunc ready() bool { return true }\n```\n\n1. Check logs\n2. Verify metrics\n"
	b.SetBytes(int64(len(answer)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		got := telegramBlocks(answer)
		if len(got) == 0 {
			b.Fatal("expected blocks")
		}
	}
}

func BenchmarkPass10SplitMarkdown(b *testing.B) {
	text := "Overview:\n```go\n" + strings.Repeat("\tresult := process(item, ctx)\n", 80) + "```\nFinished.\n" + strings.Repeat("Status line ok. ", 60)
	b.SetBytes(int64(len(text)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		parts := splitMarkdown(text, 600)
		if len(parts) < 3 {
			b.Fatalf("unexpected parts: %d", len(parts))
		}
	}
}

func TestPass10MarkdownFastPathParity(t *testing.T) {
	samples := []string{
		"",
		"Plain single line with 1.2s and version 2.0.",
		"Line 1\nLine 2\nVersion 3.14 works great!",
		"    indented code block",
		"\ttab code block",
		"Heading\n---",
		"Heading\n===",
		"1. ordered item",
		"2) ordered paren",
		"10. ten",
		"- bullet",
		"+ plus",
		"* star",
		"> quote",
		"a **bold** b",
		"a _italic_ b",
		"a ~~strike~~ b",
		"a `code` b",
		"a [link](https://example.com) b",
		"a <https://example.com> b",
		"#### H4 heading\n\n| Col A | Col B | Col C |\n|---|--:|---|\n| hello   | 42 | |\n| 日本語 | 7 | x |",
		"```md\n#### inside fence\n| a | b |\n|---|---|\n```\n",
		"Just a &amp; entity and plain text",
		"Name\n:--\nKaji",
		"Name\n  :-:\nKaji",
	}
	for _, s := range samples {
		// Verify telegramBlocks fast path matches full goldmark parse.
		got := telegramBlocks(s)
		src := []byte(s)
		doc := markdown.Parse(text.NewReader(src))
		var want []models.InputRichBlock
		if formatted(doc) {
			want = richBlocks(doc, src)
		}
		if (got == nil) != (want == nil) || len(got) != len(want) {
			t.Fatalf("telegramBlocks(%q): got len=%d (nil=%v), want len=%d (nil=%v)", s, len(got), got == nil, len(want), want == nil)
		}
		// Verify discordMarkdown fast path doesn't alter non-table/non-H4 inputs.
		if !strings.Contains(s, "####") && !strings.Contains(s, "|") {
			if gotD := discordMarkdown(s); gotD != s {
				t.Fatalf("discordMarkdown(%q) = %q, want unchanged", s, gotD)
			}
		}
	}
}
