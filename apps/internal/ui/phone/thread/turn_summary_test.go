//go:build !js

package thread

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestReplySumsUpItsTurn shows what the turn took under its last reply, and nothing under one that ends no turn.
func TestReplySumsUpItsTurn(t *testing.T) {
	said := protocol.TimelineItem{ID: "m", Type: protocol.TimelineAssistantMessage, Text: "Done."}
	ended := said
	ended.TurnDurationMs, ended.TurnToolCalls = 90_000, 3
	ended.TurnUsage = &protocol.SessionUsage{InputTokens: 45_000, OutputTokens: 1_800, TotalCostUSD: 0.42}
	for _, c := range []struct {
		name  string
		reply protocol.TimelineItem
		want  string
	}{
		{"ended", ended, "1m 30s · 3 tools · 45.0k / 1.8k · $0.4200 · 20 tok/s"},
		{"goes on", said, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := startPhone(t, core.Environment{Locale: "en"}, core.Size{Width: 390, Height: 800}, []protocol.TimelineItem{{ID: "u", Type: protocol.TimelineUserMessage, Text: "Tidy up"}, c.reply}, PhoneView)
			if c.want == "" {
				if s.Exists("id:turn-summary") {
					t.Fatal("a reply that ends no turn sums one up")
				}
				return
			}
			if !s.Exists("id:turn-summary >> text:" + c.want) {
				t.Fatalf("the reply does not say %q", c.want)
			}
			if gap := s.Find("text:"+c.want).WindowFrame().Origin.Y - s.Find("id:turn-summary").WindowFrame().Origin.Y; gap < 6 {
				t.Errorf("the line stands %v under what the reply ends with, which may be the box of some code", gap)
			}
		})
	}
}
