//go:build !js

package workspace

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A question about a command says that the command is the reason, and not only that no model could judge it.
func TestAutoReviewNoteSaysWhyACommandAsks(t *testing.T) {
	note := func(reason string) string {
		var text string
		nsgotest.Start(t, func(cx *core.Scope) core.Node {
			text = AutoReviewNote(cx, &protocol.AutoReview{Decision: protocol.AutoReviewAsk, Source: protocol.AutoReviewSourceUnavailable, Reason: reason})
			return core.View{}
		})
		return text
	}
	command, other := note(protocol.AutoReviewCodeUnknownCommand), note("")
	if command == "" || other == "" || command == other {
		t.Errorf("a command says %q, another tool %q", command, other)
	}
}
