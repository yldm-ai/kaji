//go:build !js

package office

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	companydata "github.com/yldm-ai/kaji/apps/internal/ui/screens/company"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestControlRoomOverlayShowsClusterRosterWithHostNames(t *testing.T) {
	var s *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1/ws", SkipFirstRun: true})
		game := state.NewStudio(cx, s)
		deps := companydata.ControlRoomDeps{
			App:            s,
			Game:           game,
			Kind:           func() string { return "studio" },
			Floors:         func() int { return 1 },
			FloorIndex:     core.NewSignal(cx, 0),
			House:          core.NewPersisted(cx, "test.cluster.floors", companydata.OfficeFloors{}, core.PersistOptions{}),
			Items:          game.Items,
			Find:           func(string) protocol.BotItem { return protocol.BotItem{} },
			Bots:           s.Bots.SortedBots,
			RoomName:       func(room string, _ int) string { return room },
			ProjectID:      func() string { return "" },
			SeatCount:      func() int { return 4 },
			SelectedID:     core.NewSignal(cx, ""),
			FocusRoom:      core.NewSignal(cx, ""),
			FocusSeat:      core.NewSignal(cx, -1),
			EmitBeam:       func(string, string, int, string) {},
			ExitControl:    func() {},
			DefaultStarter: func(string, int) protocol.BotCreateRequest { return protocol.BotCreateRequest{} },
		}
		return studioControlRoomOverlay(cx, deps)
	}, nsgotest.Size(1280, 900), nsgotest.Environment(core.Environment{Locale: "en", Idiom: core.IdiomDesktop}))
	app.Settle()

	now := time.Now()
	app.Post(func() {
		s.Bots.Bots.Set([]protocol.Bot{{ID: "bot-local", Name: "LocalBot", Provider: "codex"}})
		s.RemoteSessions.Set(map[string]state.RemoteHost{
			"build": {
				ID:     "build",
				Name:   "BuildBox",
				Status: state.RemoteOnline,
				Bots:   []protocol.Bot{{ID: "bot-remote", Name: "RemoteBot", Provider: "claude"}},
				Sessions: []protocol.SessionSnapshot{
					{ID: "sess-remote", Title: "Remote Build", Status: protocol.SessionStatusRunning, Provider: "codex", UpdatedAt: now},
				},
			},
			"offline": {
				ID:     "offline",
				Name:   "OfflineBox",
				Status: state.RemoteOffline,
				Bots:   []protocol.Bot{{ID: "bot-off", Name: "OffBot", Provider: "demo"}},
			},
		})
	})
	app.Settle()

	if !app.Exists("id:studio-ctrl-emp-bot-local") {
		t.Error("expected local bot in Control Room roster")
	}
	remoteBotKey := state.RemoteHostKey("build", "bot-remote")
	if !app.Exists("id:studio-ctrl-emp-" + remoteBotKey) {
		t.Errorf("expected remote bot row id:studio-ctrl-emp-%s in Control Room roster", remoteBotKey)
	}
	remoteSessKey := "session:" + state.RemoteHostKey("build", "sess-remote")
	if !app.Exists("id:studio-ctrl-emp-" + remoteSessKey) {
		t.Errorf("expected remote standalone session row id:studio-ctrl-emp-%s in Control Room roster", remoteSessKey)
	}
	if !app.Exists("id:studio-ctrl-emp-" + remoteBotKey + " >> text:/BuildBox/") {
		t.Error("expected remote bot row to include host name BuildBox")
	}
	if app.Exists("id:studio-ctrl-emp-" + state.RemoteHostKey("offline", "bot-off")) {
		t.Error("offline host bot must not appear in Control Room roster")
	}
}
