package state

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// A change to a bot that ends after the user opened another one does not call off what is read for that one.
func TestALateChangeOfABotLeavesTheOpenOneLoading(t *testing.T) {
	app, s, d := startSurfaceApp(t)
	d.reply(protocol.MsgBotAccessRemoveReq, struct{}{})
	d.reply(protocol.MsgBotMemoryGetReq, protocol.BotMemorySnapshot{BotID: "docs"})
	s.Bots.Bots.Set([]protocol.Bot{{ID: "docs"}, {ID: "review"}})
	s.Bots.SelectBot("docs")
	app.WaitUntil(5*time.Second, func() bool { return s.Bots.Memory.GetUntracked() != nil })

	read := func() {}
	answerAfter(app, d, protocol.MsgBotAccessRemoveReq, func() { s.Bots.RemoveAccessRule("docs", "rule") }, func() {
		asked := d.times(protocol.MsgBotMemoryGetReq)
		read = d.hold(protocol.MsgBotMemoryGetReq)
		d.reply(protocol.MsgBotMemoryGetReq, protocol.BotMemorySnapshot{BotID: "review"})
		s.Bots.SelectBot("review")
		app.WaitUntil(5*time.Second, func() bool { return d.times(protocol.MsgBotMemoryGetReq) > asked })
	})
	read()
	settleAnswers(app)
	if m := s.Bots.Memory.GetUntracked(); m == nil || m.BotID != "review" {
		t.Fatalf("the open bot shows the memory %+v", m)
	}
}
