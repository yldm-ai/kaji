package state

import (
	"slices"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// A bot made from inside a group joins it, and the group stays open. The dialog opened anywhere else opens the bot it made.
func TestBotMadeInAGroupJoinsIt(t *testing.T) {
	app, s, d := startSurfaceApp(t)
	b := s.Bots
	b.Groups.Set([]protocol.BotGroup{{ID: "docs", Name: "Docs", MemberBotIDs: []string{"one"}}})
	b.SelectGroup("docs")
	d.reply(protocol.MsgBotCreateReq, protocol.Bot{ID: "two", Name: "Two"})
	d.reply(protocol.MsgBotGroupUpsertReq, protocol.BotGroup{ID: "docs", Name: "Docs", MemberBotIDs: []string{"one", "two"}})
	b.OpenNewGroupBot("docs")
	b.CreateBot(protocol.BotCreateRequest{Name: "Two"}, nil)
	app.WaitUntil(5*time.Second, func() bool {
		return slices.Equal(b.Groups.GetUntracked()[0].MemberBotIDs, []string{"one", "two"})
	})
	if b.SelectedGroupID.GetUntracked() != "docs" || b.SelectedBotID.GetUntracked() != "" || b.NewBotOpen.GetUntracked() {
		t.Errorf("group %q and bot %q are open, and the dialog is open: %v", b.SelectedGroupID.GetUntracked(), b.SelectedBotID.GetUntracked(), b.NewBotOpen.GetUntracked())
	}

	joined := d.times(protocol.MsgBotGroupUpsertReq)
	d.reply(protocol.MsgBotCreateReq, protocol.Bot{ID: "three", Name: "Three"})
	// The dialog for the group is closed without a bot, and then opened from the list.
	b.OpenNewGroupBot("docs")
	b.NewBotOpen.Set(false)
	b.OpenNewBot("scratch")
	b.CreateBot(protocol.BotCreateRequest{Name: "Three"}, nil)
	app.WaitUntil(5*time.Second, func() bool { return b.SelectedBotID.GetUntracked() == "three" })
	if d.times(protocol.MsgBotGroupUpsertReq) != joined {
		t.Error("a bot made elsewhere joined the group")
	}
}
