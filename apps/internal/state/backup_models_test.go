package state

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestSessionProviderFallback(t *testing.T) {
	if got := SessionProviderFallback(nil); got.FromProvider != "" {
		t.Fatalf("nil session returned %+v", got)
	}
	if got := SessionProviderFallback(&protocol.SessionSnapshot{ID: "s1", Provider: "claude"}); got.FromProvider != "" {
		t.Fatalf("session without labels returned %+v", got)
	}
	if got := SessionProviderFallback(&protocol.SessionSnapshot{
		ID:       "s1",
		Provider: "codex",
		Labels:   map[string]string{protocol.LabelProviderFallbackFrom: "codex"},
	}); got.FromProvider != "" {
		t.Fatalf("same provider should not be active fallback: %+v", got)
	}
	got := SessionProviderFallback(&protocol.SessionSnapshot{
		ID:       "s1",
		Provider: "claude",
		Model:    "sonnet",
		Labels: map[string]string{
			protocol.LabelProviderFallbackFrom:  "codex",
			protocol.LabelProviderFallbackModel: "gpt-5",
			protocol.LabelProviderFallbackError: "429 Too Many Requests",
		},
	})
	if got.SessionID != "s1" || got.FromProvider != "codex" || got.FromModel != "gpt-5" || got.ToProvider != "claude" || got.ToModel != "sonnet" || got.Error != "429 Too Many Requests" {
		t.Fatalf("unexpected fallback info: %+v", got)
	}
}
