//go:build !js

package plugins

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func BenchmarkPass9TakesFile(b *testing.B) {
	chat := protocol.PluginChat{
		Service:     "Slack",
		MaxFileSize: 10 << 20,
		FileTypes:   []string{"application/pdf", "text/plain", "audio/*", "image/*"},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := takesFile(chat, 1024, "image/png; charset=binary"); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkPass9ValidChatID(b *testing.B) {
	id := "channel-C0123456789-thread-1798365600"
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if !validChatID(id) {
			b.Fatal("expected valid")
		}
	}
}

func TestPass9PluginsTakesFileAndValidChatIDParity(t *testing.T) {
	chat := protocol.PluginChat{Service: "Slack", MaxFileSize: 1024, FileTypes: []string{"image/*", "application/pdf"}}
	if err := takesFile(chat, 100, "IMAGE/PNG; charset=utf-8"); err != nil {
		t.Fatalf("expected image/png allowed: %v", err)
	}
	if err := takesFile(chat, 100, "application/pdf"); err != nil {
		t.Fatalf("expected pdf allowed: %v", err)
	}
	if err := takesFile(chat, 2048, "image/png"); err == nil {
		t.Fatal("expected size error")
	}
	if err := takesFile(chat, 100, "video/mp4"); err == nil {
		t.Fatal("expected type error")
	}
	for id, want := range map[string]bool{
		"":                   false,
		"abc:123":            true,
		"with space":         false,
		"ctrl\x00byte":       false,
		"日本語チャット":            true,
		"日本語 チャット":           false,
		string([]byte{0xff}): false,
	} {
		if got := validChatID(id); got != want {
			t.Errorf("validChatID(%q) = %v, want %v", id, got, want)
		}
	}
}
