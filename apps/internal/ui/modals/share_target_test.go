//go:build !js

package modals

import (
	"encoding/json"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fakehost"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestShareGoesToABotOfTheChosenComputer picks a bot for a share and then another computer, which has bots of its own.
func TestShareGoesToABotOfTheChosenComputer(t *testing.T) {
	var list atomic.Pointer[[]protocol.Bot]
	list.Store(&[]protocol.Bot{{ID: "start", Name: "Start", IsPrimary: true}})
	app := fakehost.Start(t, func(h *fakehost.Host) {
		h.Answer(protocol.MsgBotListReq, func(json.RawMessage) (any, string) { return map[string]any{"bots": *list.Load()}, "" })
	}, func(cx *core.Scope, st *state.AppState) core.Node {
		return Root{App: st, OpenDesk: func(state.NavSection) {}}.Render(cx)
	}, nsgotest.Size(1000, 760), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Locale: "en"}))
	st := app.State
	// The bots that the app reads on connecting would replace those that the test puts in their place.
	app.WaitUntil(10*time.Second, func() bool { return len(st.Bots.Bots.GetUntracked()) == 1 })
	on := func(host string, bots ...protocol.Bot) {
		list.Store(&bots)
		app.Post(func() {
			st.ConnStatus.Set("connecting")
			st.ActiveHostID.Set(host)
		})
		app.Settle()
		app.Post(func() {
			st.ServerInfo.Set(protocol.ServerInfoPayload{Features: protocol.ServerFeatures{BotSessions: true}})
			st.Bots.Bots.Set(bots)
			st.Workspaces.Set([]protocol.Workspace{{ID: "w-" + host, Title: host}})
			st.ConnStatus.Set("connected")
		})
		app.Settle()
	}
	app.Post(func() {
		st.Hosts.Set([]state.HostEntry{{ID: "a", Name: "attic", URL: "ws://10.0.0.1:6767/ws"}, {ID: "b", Name: "barn", URL: "ws://10.0.0.2:6767/ws"}})
	})
	on("a", protocol.Bot{ID: "a-first", Name: "Ada", IsPrimary: true}, protocol.Bot{ID: "a-second", Name: "Bo"})
	app.Post(func() { st.Shares.Receive([]core.SharedItem{{Text: "The login page crashes"}}) })
	app.WaitFor("id:share-target-dialog", 3*time.Second)
	app.Press("id:share-target-new")
	app.WaitFor("id:share-provider", 3*time.Second)
	app.Press("id:share-provider")
	app.WaitFor(`text:"Bo"`, 3*time.Second)
	app.Press(`text:"Bo"`)
	app.WaitFor(`id:share-provider >> text:"Bo"`, 3*time.Second)

	on("b", protocol.Bot{ID: "b-first", Name: "Cy", IsPrimary: true})
	app.Press("id:share-send")
	app.Settle()
	entries := core.Untracked(st.Scope, st.Outbox.Entries)
	if len(entries) != 1 || entries[0].WorkspaceID != "w-b" || entries[0].BotID != "b-first" {
		t.Fatalf("the share waits as %+v, want it with the bot of the chosen computer", entries)
	}
}
