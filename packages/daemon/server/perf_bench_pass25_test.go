//go:build !js

package server

import (
	"context"
	"encoding/json"
	"testing"
)

func BenchmarkPass25ServerProviderSlashCommandsDecode(b *testing.B) {
	var d Daemon
	ctx := context.Background()
	raw := json.RawMessage(`{"provider":"","cwd":"/Users/dev/workspace/kaji/packages/daemon"}`)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if got := d.providerSlashCommands(ctx, raw); got != nil {
			b.Fatalf("unexpected cmds: %v", got)
		}
	}
}

func BenchmarkPass25IsWebSocketSameOrigin(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		if !isWebSocketSameOrigin("http://localhost:6767", "127.0.0.1:6767") {
			b.Fatal("expected loopback alias match")
		}
		if !isWebSocketSameOrigin("https://tunnel.example", "tunnel.example") {
			b.Fatal("expected exact same-origin match")
		}
		if isWebSocketSameOrigin("https://evil.example", "127.0.0.1:6767") {
			b.Fatal("expected foreign origin rejected")
		}
	}
}

func TestPass25IsWebSocketSameOriginEdgeCases(t *testing.T) {
	cases := []struct {
		origin, host string
		want         bool
	}{
		{"http://127.0.0.1:6767", "127.0.0.1:6767", true},
		{"http://localhost:6767", "127.0.0.1:6767", true},
		{"http://[::1]:6767", "localhost:6767", true},
		{"https://tunnel.example", "tunnel.example", true},
		{"https://tunnel.example/evil", "tunnel.example", false},
		{"https://user@tunnel.example", "tunnel.example", false},
		{"http://localhost:5173", "127.0.0.1:6767", false},
		{"https://evil.example", "127.0.0.1:6767", false},
		{"javascript://127.0.0.1:6767", "127.0.0.1:6767", false},
		{"", "127.0.0.1:6767", false},
	}
	for _, tc := range cases {
		if got := isWebSocketSameOrigin(tc.origin, tc.host); got != tc.want {
			t.Errorf("isWebSocketSameOrigin(%q, %q) = %v, want %v", tc.origin, tc.host, got, tc.want)
		}
	}
}
