//go:build !js

package bots

import (
	"strings"
	"testing"
)

func BenchmarkPass9ChatUploads_NoLinks(b *testing.B) {
	dir := "/tmp/bot-dir"
	text := strings.Repeat("Here is the status update from the nightly build. Everything is healthy.\n", 20)
	b.SetBytes(int64(len(text)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out, names := chatUploads(dir, "", text)
		if len(out) == 0 || len(names) != 0 {
			b.Fatalf("unexpected: len=%d names=%v", len(out), names)
		}
	}
}

func BenchmarkPass9ChatUploads_WithLinks(b *testing.B) {
	dir := "/tmp/bot-dir"
	text := "Done! See ![chart](outbox/chart.png) and [report](outbox/report.pdf) and [docs](https://example.com/docs)."
	b.SetBytes(int64(len(text)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, names := chatUploads(dir, "", text)
		if len(names) != 2 {
			b.Fatalf("expected 2 names, got %v", names)
		}
	}
}

func BenchmarkPass9ChatFileName(b *testing.B) {
	pngData := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01")
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		name, mt := chatFileName("quarterly-report (final).png", pngData)
		if name == "" || mt == "" {
			b.Fatalf("unexpected: %q %q", name, mt)
		}
	}
}

func TestPass9ChatUploadsAndFileNameParity(t *testing.T) {
	text, names := chatUploads("/tmp/bot", "", "See ![img](outbox/a.png), [doc](outbox/b.pdf), [dup](outbox/a.png), and [ext](https://example.com)!")
	if text != "See , doc, dup, and [ext](https://example.com)!" {
		t.Fatalf("unexpected text: %q", text)
	}
	if len(names) != 2 || names[0] != "a.png" || names[1] != "b.pdf" {
		t.Fatalf("unexpected names: %v", names)
	}
	clean, names := chatUploads("/tmp/bot", "", "  hello world  ")
	if clean != "hello world" || len(names) != 0 {
		t.Fatalf("unexpected clean: %q %v", clean, names)
	}
	pngData := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01")
	name, mt := chatFileName("...bad/path\\..file name (1)", pngData)
	if name != "file_name__1_.png" || mt != "image/png" {
		t.Fatalf("chatFileName = %q, %q", name, mt)
	}
}
