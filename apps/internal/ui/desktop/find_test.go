//go:build !js

package desktop_test

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/desktop"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestThePaletteFindsInTheChat runs "Find in pane" from the command center over a chat, over the split beside it that was written in last, and over a side chat, whose composer has the keyboard. The find bar opens with the keyboard, as it does by the key, also when the keyboard is elsewhere.
func TestThePaletteFindsInTheChat(t *testing.T) {
	const (
		wait = 5 * time.Second
		row  = "id:command-center-palette >> role:option Find in pane"
	)
	for name, c := range map[string]struct {
		show func(*state.AppState)
		pane string
	}{
		"the chat":                    {func(*state.AppState) {}, "id:pane-chat"},
		"the split":                   {func(s *state.AppState) { s.OpenSessionSplit("s-2"); s.FocusedChatPane.Set(state.ChatPaneSplit) }, "id:pane-session-split"},
		"a side chat beside the chat": {func(s *state.AppState) { s.SideChatID.Set("s-3"); s.SplitPane.Set(state.PaneSideChat) }, "id:pane-side-chat"},
		"a side chat beside a pane without anything to find": {func(s *state.AppState) {
			s.SideChatID.Set("s-3")
			s.SplitPane.Set(state.PaneSideChat)
			s.ActivePane.Set(state.PaneScripts)
		}, "id:pane-side-chat"},
	} {
		t.Run(name, func(t *testing.T) {
			var s *state.AppState
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				s = state.NewAppState(cx, state.BootOptions{Client: desktop.ADE.Client, DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
				return desktop.Root{Client: desktop.ADE, App: s}
			}, nsgotest.Size(1280, 800), nsgotest.Environment(core.Environment{Locale: "en", OS: core.OSMacOS, Idiom: core.IdiomDesktop}), fixture.EnglishStorage(nil))
			app.Post(func() {
				s.Workspaces.Set([]protocol.Workspace{{ID: "ws", Title: "Orders", Cwd: "/work"}})
				s.Sessions.Set([]protocol.SessionSnapshot{{ID: "s-1", WorkspaceID: "ws", Title: "One"}, {ID: "s-2", WorkspaceID: "ws", Title: "Two"}, {ID: "s-3", WorkspaceID: "ws", ParentSessionID: "s-1", SideChatOf: "s-1", Title: "Three"}})
				s.ActiveNav.Set(state.NavWorkspace)
				s.SelectedWorkspaceID.Set("ws")
				s.SelectedSessionID.Set("s-1")
				s.ActivePane.Set(state.PaneChat)
				for _, id := range []string{"s-1", "s-2", "s-3"} {
					s.TimelineSignal(id).Set([]protocol.TimelineRow{{SessionID: id, Sequence: 1, Item: protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: "Look at the orders"}}})
				}
				c.show(s)
			})
			app.WaitFor(c.pane, wait)
			if c.pane == "id:pane-side-chat" {
				app.Press("id:side-chat-composer")
			}
			app.Key("mod+k")
			app.WaitFor("id:command-center-palette", wait)
			app.Type("id:command-center-palette >> role:textbox", "find in pane")
			app.WaitFor(row, wait)
			if !app.Enabled(row) {
				t.Fatal("the command is dimmed")
			}
			app.Key("enter")
			app.WaitFor(c.pane+" >> id:chat-find-input", wait)
			app.Settle()
			if !app.Find(c.pane + " >> id:chat-find-input").Focused {
				t.Fatal("the find bar has not got the keyboard")
			}
			app.Key("escape")
			app.WaitForGone(c.pane+" >> id:chat-find-input", wait)

			// The key does the same while the keyboard is outside of the chats.
			app.Focus("id:session-tab-s-1")
			app.Key("mod+f")
			app.WaitFor(c.pane+" >> id:chat-find-input", wait)
		})
	}
}
