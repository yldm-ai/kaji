//go:build !js

package chatapp

import (
	"testing"

	"github.com/yuin/goldmark/ast"
)

func BenchmarkPass18AsMarkdown_PlainText(b *testing.B) {
	answer := "All 42 unit tests passed cleanly in 1.2s. The staging deployment finished and health checks are green."
	b.SetBytes(int64(len(answer)))
	b.ReportAllocs()
	for b.Loop() {
		if _, ok := asMarkdown(answer, func(ast.Node, []byte) bool { return true }); ok {
			b.Fatal("expected plain text")
		}
	}
}

func BenchmarkPass18AsMarkdown_Formatted(b *testing.B) {
	answer := "### Deployment Status\n\nFinished rolling out **v0.2.1** with *zero* downtime.\nSee [release notes](https://example.com/releases/v0.2.1) and `kaji status`.\n\n- Check logs\n- Verify metrics\n"
	b.SetBytes(int64(len(answer)))
	b.ReportAllocs()
	for b.Loop() {
		md, ok := asMarkdown(answer, dingtalkShows)
		if !ok || md == "" {
			b.Fatal("expected markdown")
		}
	}
}

func BenchmarkPass18DingTalkMarkdownAndTitle(b *testing.B) {
	answer := "### Deployment Status\n\nFinished rolling out **v0.2.1** with *zero* downtime.\nSee [release notes](https://example.com/releases/v0.2.1) and `kaji status`.\n\n- Check logs\n- Verify metrics\n"
	b.SetBytes(int64(len(answer)))
	b.ReportAllocs()
	for b.Loop() {
		md, title, ok := asMarkdownWithTitle(answer, dingtalkShows, dingtalkTitle)
		if !ok || md == "" || title == "" {
			b.Fatal("expected markdown and title")
		}
	}
}

func TestPass18ChatAppParity(t *testing.T) {
	samples := []string{
		"plain message with no markdown at all",
		"### Heading\n\nLine one\nLine two with **bold** and `code`",
		"**bold** only on one line",
		"a\nb\nc",
	}
	for _, s := range samples {
		md, title, ok := asMarkdownWithTitle(s, dingtalkShows, dingtalkTitle)
		wantMD, wantOK := asMarkdown(s, dingtalkShows)
		if ok != wantOK || md != wantMD {
			t.Fatalf("asMarkdownWithTitle(%q) = (%q, %v), want (%q, %v)", s, md, ok, wantMD, wantOK)
		}
		if ok {
			wantTitle := firstWords(s, dingtalkTitle)
			if title != wantTitle {
				t.Fatalf("title(%q) = %q, want %q", s, title, wantTitle)
			}
		}
	}
	if got := feishuText("text", `{"text":"hello \"world\"\nline2"}`); got != "hello \"world\"\nline2" {
		t.Fatalf("feishuText text = %q", got)
	}
	if got := feishuText("text", `{"text":123}`); got != "" {
		t.Fatalf("feishuText non-string = %q", got)
	}
	if got := feishuText("post", `{"title":"T","content":[[{"tag":"text","text":"a"},{"tag":"a","text":"b","href":"https://x.io"},{"tag":"at","user_id":"u1"}]]}`); got != "T\nab (https://x.io)u1" {
		t.Fatalf("feishuText post = %q", got)
	}
	if got := escapeFeishuTags("plain text"); got != "plain text" {
		t.Fatalf("escapeFeishuTags plain = %q", got)
	}
	if got := escapeFeishuTags("hi <at user_id=\"all\">all</at>"); got != "hi <\u200bat user_id=\"all\">all<\u200b/at>" {
		t.Fatalf("escapeFeishuTags tag = %q", got)
	}
}

func BenchmarkPass18FeishuText(b *testing.B) {
	plainJSON := `{"text":"Please review the latest PR #1690 and summarize any remaining performance bottlenecks."}`
	postJSON := `{"title":"Status Update","content":[[{"tag":"text","text":"Build passed: "},{"tag":"a","text":"PR #1690","href":"https://github.com/yldm-ai/kaji/pull/1690"}],[{"tag":"at","user_id":"ou_12345"},{"tag":"text","text":" ready to deploy"}]]}`
	b.Run("Text", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if got := feishuText("text", plainJSON); got == "" {
				b.Fatal("empty")
			}
		}
	})
	b.Run("Post", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if got := feishuText("post", postJSON); got == "" {
				b.Fatal("empty")
			}
		}
	})
}
