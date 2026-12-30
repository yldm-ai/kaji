package state

import (
	"fmt"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A list of the bots that was asked for before their order changed, here or on another device, does not bring the old order back.
func TestALateListKeepsTheOrderOfTheBots(t *testing.T) {
	app, s, d := startSurfaceApp(t)
	b := s.Bots
	bots := func(ids ...string) map[string]any {
		list := make([]protocol.Bot, len(ids))
		for i, id := range ids {
			list[i] = protocol.Bot{ID: id, Name: id, Order: i + 1}
		}
		return map[string]any{"bots": list}
	}
	d.reply(protocol.MsgBotListReq, bots("a", "b", "c"))
	d.reply(protocol.MsgBotGroupListReq, map[string]any{"groups": []protocol.BotGroup{}})
	d.reply(protocol.MsgBotOrderReq, struct{}{})
	shown := func() []string { return core.Untracked(s.Scope, b.SortedIDs) }
	// loading asks for the list, whose answer has arrived but does not land before the function it returns is called.
	loads := 0
	loading := func() (land func()) {
		loads++
		mark := strconv.Itoa(loads)
		d.reply(protocol.MsgBotTemplatesReq, map[string]any{"templates": []protocol.BotTemplate{{ID: mark}}})
		release := d.hold(protocol.MsgBotGroupListReq)
		groups := d.times(protocol.MsgBotGroupListReq)
		app.Post(b.Refresh)
		app.WaitUntil(5*time.Second, func() bool { return d.times(protocol.MsgBotGroupListReq) > groups })
		return func() {
			release()
			app.WaitUntil(5*time.Second, func() bool { list := b.Templates.GetUntracked(); return len(list) == 1 && list[0].ID == mark })
			app.Settle()
		}
	}
	loading()()
	if got := shown(); !slices.Equal(got, []string{"a", "b", "c"}) {
		t.Fatalf("listed: %v", got)
	}

	land := loading()
	app.Post(func() { b.Move("c", "a") })
	land()
	if got := shown(); !slices.Equal(got, []string{"c", "a", "b"}) {
		t.Fatalf("after a move here: %v", got)
	}

	land = loading()
	app.Post(func() { b.ApplyOrder([]string{"b", "c", "a"}) })
	land()
	if got := shown(); !slices.Equal(got, []string{"b", "c", "a"}) {
		t.Fatalf("after a move on another device: %v", got)
	}

	// A list asked for after it is the host's own.
	loading()()
	if got := shown(); !slices.Equal(got, []string{"a", "b", "c"}) {
		t.Fatalf("a later list: %v", got)
	}
}

func TestPlaceBotsNumbersTheOnesInTheList(t *testing.T) {
	bots := make([]protocol.Bot, 12)
	ids := make([]string, 10)
	for i := range bots {
		bots[i] = protocol.Bot{ID: fmt.Sprintf("b-%02d", i)}
	}
	for i := range ids {
		ids[i] = fmt.Sprintf("b-%02d", 9-i)
	}
	placeBots(bots, ids)
	if bots[9].Order != 1 || bots[0].Order != 10 || bots[10].Order != 0 {
		t.Fatalf("placeBots orders: b9=%d b0=%d b10=%d", bots[9].Order, bots[0].Order, bots[10].Order)
	}
}
