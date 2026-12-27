//go:build !js

package thread

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// The phone closes what the agent wrote down when it compacted as well, and a tap opens it within the width of the screen.
func TestPhoneCompactionOpensWhatTheAgentKept(t *testing.T) {
	const next = "Next: run the tests."
	rows := append(loginTurn(), protocol.TimelineItem{Type: protocol.TimelineCompaction, Compaction: &protocol.CompactionDetail{Trigger: protocol.CompactionAuto, BeforeTokens: 182000, AfterTokens: 31000, Kept: "The helper is renamed.\n\n" + next}})
	s := startPhone(t, core.Environment{Locale: "en"}, core.Size{Width: 390, Height: 844}, rows, threadPage)
	s.Settle()
	if !s.Exists("id:compaction-open") || s.Exists("id:compaction-kept") {
		t.Fatal("the summary is open, or the line leads nowhere")
	}
	s.Press("id:compaction-open")
	s.Settle()
	if !s.Exists("text:" + next) {
		t.Fatal("a tap does not open the summary")
	}
	fitsPhone(t, s, 390)
	s.Press("id:compaction-open")
	s.Settle()
	if s.Exists("id:compaction-kept") {
		t.Fatal("a second tap does not close it")
	}
}
