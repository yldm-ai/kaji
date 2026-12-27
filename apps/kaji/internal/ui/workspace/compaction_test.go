//go:build !js

package workspace

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui/chat"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// What the agent wrote down when it compacted is closed under the divider until a press opens it. Without such a text there is nothing to press.
func TestCompactionOpensWhatTheAgentKept(t *testing.T) {
	const next = "Next: run the tests."
	for name, kept := range map[string]string{"with a summary": "## Where we are\n\nThe helper is renamed.\n\n" + next, "without one": ""} {
		t.Run(name, func(t *testing.T) {
			row := protocol.TimelineRow{SessionID: "a", Epoch: 1, Sequence: 1, Item: protocol.TimelineItem{Type: protocol.TimelineCompaction, Compaction: &protocol.CompactionDetail{Trigger: protocol.CompactionAuto, Kept: kept}}}
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				app := state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
				return TimelineRowNode(cx, app, func() string { return "a" }, func() protocol.TimelineRow { return row }, chat.NewConversationState(cx), map[int64]*core.Ref{})
			}, nsgotest.Size(600, 400))
			app.Settle()
			if got := app.Find("id:compaction-summary").Text; got != "Auto-compacted" {
				t.Fatalf("the divider says %q", got)
			}
			if app.Exists("id:compaction-open") != (kept != "") || app.Exists("id:compaction-kept") {
				t.Fatal("the summary is open, or the divider leads nowhere")
			}
			if kept == "" {
				return
			}
			app.Press("id:compaction-open")
			app.Settle()
			if !app.Exists("text:" + next) {
				t.Fatal("a press does not open the summary")
			}
			app.Press("id:compaction-open")
			app.Settle()
			if app.Exists("id:compaction-kept") {
				t.Fatal("a second press does not close it")
			}
		})
	}
}
