//go:build !js

package workspace

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui/chat"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A turn whose folder did not open says what to do on the computer, names the folder and offers to try again.
func TestHeldFolderRow(t *testing.T) {
	row := protocol.TimelineRow{SessionID: "a", Epoch: 1, Sequence: 2, Item: protocol.TimelineItem{Type: protocol.TimelineError, ErrorCode: protocol.ErrorCodeTurnFolderHeld, Text: "the folder /work/shop cannot be opened"}}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		app := state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		app.Sessions.Set([]protocol.SessionSnapshot{{ID: "a", Provider: "demo", Title: "Tidy the shop", Status: protocol.SessionStatusError}})
		app.TimelineSignal("a").Set([]protocol.TimelineRow{{SessionID: "a", Epoch: 1, Sequence: 1, Item: protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: "tidy up"}}, row})
		return TimelineRowNode(cx, app, func() string { return "a" }, func() protocol.TimelineRow { return row }, chat.NewConversationState(cx), map[int64]*core.Ref{})
	}, nsgotest.Size(600, 400))
	app.Settle()
	for _, want := range []string{"text:" + locales.In("en").TurnFolderHeld(), "text:" + row.Item.Text, "id:chat-try-again"} {
		if len(app.QueryAll(want)) == 0 {
			t.Errorf("the row shows no %s", want)
		}
	}
}
