package protocol

import "testing"

func TestAccountPoolKindsAndEnv(t *testing.T) {
	for _, kind := range []string{"claude", "codex", "antigravity", "grok"} {
		if !IsAccountPoolKind(kind) {
			t.Errorf("IsAccountPoolKind(%q) = false, want true", kind)
		}
		if env := ProviderAccountEnv(kind); env == "" {
			t.Errorf("ProviderAccountEnv(%q) is empty", kind)
		}
		if !ProviderTakesAnother(kind) {
			t.Errorf("ProviderTakesAnother(%q) = false, want true", kind)
		}
		if ov := OverflowProvider(kind); ov == "" || ov == kind {
			t.Errorf("OverflowProvider(%q) = %q, want EveryAPI overflow provider", kind, ov)
		}
	}
	for _, other := range []string{"", "demo", "kaji", "everyapi-claude", "cursor", "pi"} {
		if IsAccountPoolKind(other) {
			t.Errorf("IsAccountPoolKind(%q) = true, want false", other)
		}
	}
}
