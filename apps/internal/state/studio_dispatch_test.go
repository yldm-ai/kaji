//go:build !js && !ios && !android

package state

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestRefusedOrderKeepsItsStarter sends an order with a new starter, which the host creates before it refuses the order. The next try goes to that bot, and the order after it gets a starter of its own.
func TestRefusedOrderKeepsItsStarter(t *testing.T) {
	app, s, d := startSurfaceApp(t)
	d.reply(protocol.MsgBotCreateReq, protocol.Bot{ID: "mira", Name: "Mira"})
	d.reply(protocol.MsgStudioOrderReq, protocol.BotItem{ID: "item", BotID: "mira", Studio: &protocol.StudioMission{}})
	var game *StudioState
	app.Post(func() { game = NewStudio(s.Scope, s) })
	app.Settle()
	taken := 0
	send := func() {
		t.Helper()
		orders := d.times(protocol.MsgStudioOrderReq)
		app.Post(func() {
			game.Ready.Set(true)
			off := false
			game.Dispatch(protocol.StudioOrder{Room: "product", Brief: "Ship it"}, protocol.BotCreateRequest{Name: "Mira", Provider: "demo", LookAroundEnabled: &off}, func(protocol.BotItem) { taken++ })
		})
		app.WaitUntil(5*time.Second, func() bool {
			return d.times(protocol.MsgStudioOrderReq) == orders+1 && !game.Busy.GetUntracked()
		})
		app.Settle()
	}
	d.fail("the budget is spent", protocol.MsgStudioOrderReq)
	send()
	send()
	if n := d.times(protocol.MsgBotCreateReq); n != 1 {
		t.Fatalf("two tries of one order created %d bots", n)
	}
	d.mu.Lock()
	delete(d.fails, protocol.MsgStudioOrderReq)
	d.mu.Unlock()
	send()
	if n := d.times(protocol.MsgBotCreateReq); n != 1 || taken != 1 {
		t.Fatalf("the order was taken %d times, with %d bots", taken, n)
	}
	send()
	if n := d.times(protocol.MsgBotCreateReq); n != 2 {
		t.Errorf("the next order has %d bots created in all, want one of its own", n)
	}
}
