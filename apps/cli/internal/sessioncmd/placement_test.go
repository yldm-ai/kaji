package sessioncmd

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestTierFlag(t *testing.T) {
	for _, tc := range []struct {
		tier string
		auto bool
		ok   bool
	}{{"", false, true}, {"", true, true}, {"heavy", true, true}, {"heavy", false, false}, {"huge", true, false}} {
		got, err := (&placementFlags{tier: tc.tier}).size(tc.auto)
		if (err == nil) != tc.ok || tc.ok && got != protocol.TaskTier(tc.tier) {
			t.Errorf("--tier %q with auto %v: %q, %v", tc.tier, tc.auto, got, err)
		}
	}
}
