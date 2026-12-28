//go:build !js

package cloud

import (
	"strings"
	"testing"
)

func BenchmarkPass12NamedRepos_NoSlash(b *testing.B) {
	text := strings.Repeat("Please run the unit tests and fix any race conditions in the daemon server. ", 8)
	owners := []string{"yldm-ai", "nsgo-dev"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if got := NamedRepos(text, owners); len(got) != 0 {
			b.Fatalf("unexpected: %v", got)
		}
	}
}

func BenchmarkPass12NamedRepos_WithPathsNoOwnerMatch(b *testing.B) {
	text := "Edit packages/daemon/server/event_hooks.go and packages/protocol/mask_keys.go, then run go test ./packages/daemon/server/..."
	owners := []string{"yldm-ai", "nsgo-dev"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if got := NamedRepos(text, owners); len(got) != 0 {
			b.Fatalf("unexpected: %v", got)
		}
	}
}

func BenchmarkPass12NamedRepos_WithMatch(b *testing.B) {
	text := "Compare yldm-ai/kaji against https://github.com/nsgo-dev/nsgo and check packages/daemon/server/event_hooks.go."
	owners := []string{"yldm-ai", "nsgo-dev"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if got := NamedRepos(text, owners); len(got) != 2 {
			b.Fatalf("unexpected: %v", got)
		}
	}
}

func BenchmarkPass12GitHubRepo(b *testing.B) {
	inputs := []string{
		"git@github.com:yldm-ai/kaji.git",
		"https://github.com/nsgo-dev/nsgo",
		"yldm-ai/kaji",
		"https://gitlab.com/other/repo",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = GitHubRepo(inputs[i&3])
	}
}
