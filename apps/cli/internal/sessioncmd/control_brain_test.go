//go:build !js

package sessioncmd

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestBrainDetail(t *testing.T) {
	for name, c := range map[string]struct {
		e    protocol.BrainEntry
		want string
	}{
		"an answer":                        {protocol.BrainEntry{Did: protocol.BrainAnswered, Text: "Keep it", Why: "it is reversible"}, "Keep it"},
		"a message that did not arrive":    {protocol.BrainEntry{Did: protocol.BrainFailed, Text: "Keep it", Why: "the host is offline"}, "the host is offline"},
		"a verdict":                        {protocol.BrainEntry{Did: protocol.BrainSettled, Text: "tk-1 is rejected", Why: "it subtracts"}, "tk-1 is rejected: it subtracts"},
		"something that only has a reason": {protocol.BrainEntry{Did: protocol.BrainPerson, Why: "it costs money"}, "it costs money"},
	} {
		if got := brainDetail(c.e); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}
