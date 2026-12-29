package state

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// A bot that cannot be called says why and leaves no call behind, and one that is paused, or on a host that cannot open its conversation, offers none.
func TestBotThatCannotBeCalled(t *testing.T) {
	app, s, d := startSurfaceApp(t)
	const why = "the bot is paused"
	d.fail(why, protocol.MsgBotCallReq)
	app.Post(func() { s.Call.StartBot("luna") })
	app.WaitFor("text:"+why, 5*time.Second)
	if s.Call.active() || s.Call.Opening.GetUntracked() != "" {
		t.Fatalf("a refused call goes on, opening %q", s.Call.Opening.GetUntracked())
	}

	luna := protocol.Bot{ID: "luna", Name: "Luna"}
	can := func(b protocol.Bot, f protocol.ServerFeatures) (ok bool) {
		app.Post(func() {
			info := s.ServerInfo.GetUntracked()
			info.Features, info.Access = f, &protocol.SessionAccess{Permissions: []protocol.DaemonPermission{protocol.PermWorkspaceWrite}}
			s.ServerInfo.Set(info)
			s.ConnStatus.Set("connected")
			ok = s.Call.CanCallBot(b)
		})
		app.Settle()
		return ok
	}
	both := protocol.ServerFeatures{VoiceCall: true, BotCall: true}
	if !can(luna, both) {
		t.Error("the bot cannot be called")
	}
	if can(luna, protocol.ServerFeatures{VoiceCall: true}) {
		t.Error("an older host offers calls with bots")
	}
	luna.Paused = true
	if can(luna, both) {
		t.Error("a paused bot can be called")
	}
}
