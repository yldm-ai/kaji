package state

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func groupTexts(b *BotsState) (out []string) {
	for _, m := range b.GroupMessages.GetUntracked() {
		out = append(out, m.Content)
	}
	return out
}

// What a slow load read of a group before something happened in it does not take that back.
func TestLateGroupAnswersKeepWhatHappenedMeanwhile(t *testing.T) {
	message := func(text string) protocol.BotGroupMessage {
		return protocol.BotGroupMessage{ID: text, GroupID: "docs", Content: text}
	}
	const kind = protocol.MsgBotGroupMessagesReq
	for _, c := range []struct {
		name string
		then func(b *BotsState)
		want []string
	}{
		{"cleared", func(b *BotsState) {
			b.ApplyGroupChanged(protocol.BotGroupChangedEvent{GroupID: "docs", Cleared: true, Group: &protocol.BotGroup{ID: "docs"}})
		}, nil},
		{"written to", func(b *BotsState) { b.ApplyGroupMessage(message("new")) }, []string{"old", "new"}},
	} {
		for load, ask := range map[string]func(*BotsState){"details": func(b *BotsState) { b.LoadGroupDetails("docs") }, "messages": func(b *BotsState) { b.LoadGroupMessages("docs") }} {
			t.Run(c.name+"/"+load, func(t *testing.T) {
				app, s, d := startSurfaceApp(t)
				b := s.Bots
				d.reply(kind, map[string]any{"messages": []protocol.BotGroupMessage{message("old")}})
				b.SelectGroup("docs")
				app.WaitUntil(5*time.Second, func() bool { return len(b.GroupMessages.GetUntracked()) == 1 })
				answerAfter(app, d, kind, func() { ask(b) }, func() { c.then(b) })
				if got := groupTexts(b); len(got) != len(c.want) || len(got) > 0 && got[len(got)-1] != c.want[len(c.want)-1] {
					t.Errorf("the group shows %q, want %q", got, c.want)
				}
			})
		}
	}
}

// A group's page never shows the messages of the group before it.
func TestGroupPageShowsOnlyItsOwnMessages(t *testing.T) {
	app, s, d := startSurfaceApp(t)
	b := s.Bots
	d.reply(protocol.MsgBotGroupMessagesReq, map[string]any{"messages": []protocol.BotGroupMessage{{ID: "m", GroupID: "docs", Content: "old"}}})
	d.reply(protocol.MsgBotItemListReq, map[string]any{"items": []protocol.BotItem{{ID: "i", GroupID: "docs", Title: "Write"}}})
	b.SelectGroup("docs")
	app.WaitUntil(5*time.Second, func() bool { return len(b.GroupMessages.GetUntracked()) == 1 && len(b.GroupItems.GetUntracked()) == 1 })
	d.fail("not answered", protocol.MsgBotGroupMessagesReq, protocol.MsgBotItemListReq)
	b.SelectGroup("ops")
	settleAnswers(app)
	if got, items := groupTexts(b), b.GroupItems.GetUntracked(); len(got) != 0 || len(items) != 0 {
		t.Errorf("the next group shows %q and the work items %+v", got, items)
	}
}

// A load that began before the shared memory was saved does not show the memory from before.
func TestLateGroupMemoryKeepsTheSave(t *testing.T) {
	app, s, d := startSurfaceApp(t)
	b := s.Bots
	d.reply(protocol.MsgBotGroupMemoryGetReq, protocol.BotGroupMemorySnapshot{GroupID: "docs", SharedMemory: "before"})
	d.reply(protocol.MsgBotGroupMemorySetReq, protocol.BotGroupMemorySnapshot{GroupID: "docs", SharedMemory: "saved"})
	b.SelectGroup("docs")
	shows := func(want string) func() bool {
		return func() bool {
			snap := b.GroupMemory.GetUntracked()
			return snap != nil && snap.SharedMemory == want
		}
	}
	app.WaitUntil(5*time.Second, shows("before"))
	answerAfter(app, d, protocol.MsgBotGroupMemoryGetReq, func() { b.LoadGroupDetails("docs") }, func() {
		b.SaveGroupMemory("docs", "saved")
		app.WaitUntil(5*time.Second, shows("saved"))
	})
	if !shows("saved")() {
		t.Errorf("the memory shows %q", b.GroupMemory.GetUntracked().SharedMemory)
	}
}
