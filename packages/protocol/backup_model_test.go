package protocol

import (
	"slices"
	"testing"
)

func TestProviderFallbackRotation(t *testing.T) {
	cases := []struct {
		provider string
		extends  string
		want     []string
	}{
		{provider: "codex", want: []string{"claude", "antigravity"}},
		{provider: "claude", want: []string{"antigravity", "codex"}},
		{provider: "antigravity", want: []string{"codex", "claude"}},
		{provider: "everyapi-codex", want: []string{"everyapi-claude", "everyapi-antigravity"}},
		{provider: "everyapi-claude", want: []string{"everyapi-antigravity", "everyapi-codex"}},
		{provider: "everyapi-antigravity", want: []string{"everyapi-codex", "everyapi-claude"}},
		{provider: "work-codex", extends: "codex", want: []string{"claude", "antigravity"}},
		{provider: "work-claude", extends: "everyapi-claude", want: []string{"everyapi-antigravity", "everyapi-codex"}},
		{provider: "opencode", want: nil},
		{provider: "demo", want: nil},
		{provider: "", want: nil},
	}
	for _, tc := range cases {
		got := ProviderFallbackRotation(tc.provider, tc.extends)
		if !slices.Equal(got, tc.want) {
			t.Errorf("ProviderFallbackRotation(%q, %q) = %v, want %v", tc.provider, tc.extends, got, tc.want)
		}
	}
}
