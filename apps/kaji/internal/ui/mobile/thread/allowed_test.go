package thread

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A turn in auto mode says in one line how much was approved. A tap opens the decisions under it and closes them, and what was refused stays on its own.
func TestPhoneFoldsAllowedActions(t *testing.T) {
	turn := loginTurn()
	review := func(target string, d protocol.AutoReviewDecision) {
		turn = append(turn, protocol.TimelineItem{Type: protocol.TimelineAutoReview, AutoReview: &protocol.AutoReview{Decision: d, Source: protocol.AutoReviewSourceModel, ToolName: "Bash", Target: target, Reason: "It only reads."}})
	}
	review("git status", protocol.AutoReviewAllow)
	review("git diff", protocol.AutoReviewAllow)
	review("git push --force", protocol.AutoReviewBlock)
	s := startPhone(t, core.Environment{Locale: "en"}, core.Size{Width: 390, Height: 844}, turn, PhoneView)
	s.Settle()
	if got := s.Find("id:thread-allowed >> text:/./").Text; got != "2 actions approved automatically" {
		t.Fatalf("the line says %q", got)
	}
	if n := len(s.Query("text:/^Auto review approved/")); n != 0 {
		t.Fatalf("%d approvals show beside the line", n)
	}
	s.WaitFor("text:/^Auto review blocked/", time.Second)
	s.Press("id:thread-allowed")
	s.WaitUntil(3*time.Second, func() bool { return len(s.Query("id:thread-allowed-list >> text:/^Auto review approved/")) == 2 })
	s.Press("id:thread-allowed")
	s.WaitForGone("id:thread-allowed-list", 3*time.Second)
}
