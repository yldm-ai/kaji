//go:build !js

package state

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/daemon/agents/browserauto"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func controlRequest(command, tab string) protocol.BrowserAutomationRequest {
	return protocol.BrowserAutomationRequest{RequestID: "r", SessionID: "one", WorkspaceID: "ws", Command: protocol.BrowserAutomationCommand{Command: command, BrowserID: tab, Ref: "@e1", Text: "Sign in"}}
}

func refusedWith(r *protocol.BrowserAutomationResponse) string {
	if r == nil {
		return ""
	}
	return r.Error.Code
}

// TestTakenOverTabIsTheUsers keeps every command from a tab while the user is at it, reading ones too, and tells the session once how it ended.
func TestTakenOverTabIsTheUsers(t *testing.T) {
	s, app := startLinks(t, "local")
	b := s.Browser
	app.Post(func() {
		tab := b.OpenTab("ws", "https://example.com/login", true, true).ID
		other := b.OpenTab("ws", "https://example.com/", false, false).ID
		can := func(id string) bool { return core.Untracked(s.Scope, func() bool { return b.CanTakeOver(id) }) }
		if !can(tab) || can(other) {
			t.Error("only a tab that sessions use can be taken over")
		}
		b.TakeOver(tab)
		if can(tab) {
			t.Error("a tab is taken over twice")
		}
		for _, c := range protocol.BrowserAutomationCommandNames {
			if got := refusedWith(b.refusal(controlRequest(c, tab))); got != protocol.BrowserErrUserControl {
				t.Errorf("%s on a taken tab: %q", c, got)
			}
			if got := refusedWith(b.refusal(controlRequest(c, other))); got != "" {
				t.Errorf("%s on another tab: %q", c, got)
			}
		}
		b.handleAutomation(controlRequest(protocol.BrowserCmdCloseTab, tab))
		if _, open := b.Tab(tab); !open {
			t.Error("a session closed the tab the user is at")
		}

		h := b.control.holds.GetUntracked()[tab]
		waiting := b.awaitUser(tab)
		if got := b.stopAwaiting(tab, waiting); got != protocol.BrowserUserWaiting {
			t.Errorf("a wait that ran out: %q", got)
		}
		waiting = b.awaitUser(tab)
		b.ApprovePayment(tab, h.ID)
		b.GiveBack(tab, h.ID+1)
		if !b.userTookOver(tab) {
			t.Error("a press for another question gave the tab back")
		}
		b.GiveBack(tab, h.ID)
		if got := <-waiting; got != protocol.BrowserUserDone {
			t.Errorf("outcome = %q", got)
		}
		if got := <-b.awaitUser(tab); got != protocol.BrowserUserNone {
			t.Errorf("the outcome came twice: %q", got)
		}
		if refusedWith(b.refusal(controlRequest(protocol.BrowserCmdClick, tab))) != "" {
			t.Error("the tab stays closed to sessions")
		}

		// Nobody waited when it ended, so the next wait hears it.
		b.handleAutomation(controlRequest(protocol.BrowserCmdHandOver, tab))
		h = b.control.holds.GetUntracked()[tab]
		if h.Kind != BrowserHoldAsked || h.Reason != "Sign in" || h.SessionID != "one" {
			t.Errorf("hold = %+v", h)
		}
		b.stopAwaiting(tab, b.control.waiters[tab][0])
		b.Decline(tab, h.ID)
		if got := <-b.awaitUser(tab); got != protocol.BrowserUserDeclined {
			t.Errorf("late outcome = %q", got)
		}

		b.TakeOver(tab)
		waiting = b.awaitUser(tab)
		b.CloseTab(tab)
		if got := <-waiting; got != "" {
			t.Errorf("a closed tab: %q", got)
		}
		if len(b.control.holds.GetUntracked())+len(b.control.waiters)+len(b.control.outcomes) != 0 {
			t.Error("a closed tab leaves something behind")
		}
	})
	app.Settle()
}

// TestPaymentNeedsAnApprovalOfItsOwn lets a payment through once after it was approved, and asks again for everything that differs from what the user saw.
func TestPaymentNeedsAnApprovalOfItsOwn(t *testing.T) {
	s, app := startLinks(t, "local")
	b := s.Browser
	app.Post(func() {
		const page = "https://shop.example/checkout"
		tab := b.OpenTab("ws", page, true, true).ID
		pay := browserauto.Payment{Host: "shop.example", Label: "Place order", Amount: "$42.10"}
		click := controlRequest(protocol.BrowserCmdClick, tab)
		ask := func(req protocol.BrowserAutomationRequest, page string, p browserauto.Payment) bool {
			return refusedWith(b.AskToPay(req, page, p)) == protocol.BrowserErrApproval
		}
		approve := func() {
			t.Helper()
			h := b.control.holds.GetUntracked()[tab]
			if h.Kind != BrowserHoldPayment {
				t.Fatalf("no payment waits: %+v", h)
			}
			b.ApprovePayment(tab, h.ID)
		}

		if !ask(click, page, pay) {
			t.Fatal("paid without asking")
		}
		if refusedWith(b.refusal(controlRequest(protocol.BrowserCmdSnapshot, tab))) != "" {
			t.Error("the session cannot read the page while it waits")
		}
		for _, c := range []string{protocol.BrowserCmdClick, protocol.BrowserCmdFill, protocol.BrowserCmdNavigate, protocol.BrowserCmdEvaluate, protocol.BrowserCmdCloseTab} {
			if refusedWith(b.refusal(controlRequest(c, tab))) != protocol.BrowserErrApproval {
				t.Errorf("%s changes the page the user decides about", c)
			}
		}
		b.GiveBack(tab, b.control.holds.GetUntracked()[tab].ID)
		if _, held := b.control.holds.GetUntracked()[tab]; !held {
			t.Error("a payment was let go without a decision")
		}
		approve()
		if got := <-b.awaitUser(tab); got != protocol.BrowserUserApproved {
			t.Errorf("outcome = %q", got)
		}
		if ask(click, page, pay) {
			t.Error("asked again for the approved payment")
		}
		if !ask(click, page, pay) {
			t.Error("one approval paid twice")
		}
		approve()

		dearer, elsewhere := pay, click
		dearer.Amount = "$420.10"
		elsewhere.SessionID = "two"
		script := controlRequest(protocol.BrowserCmdEvaluate, tab)
		for name, asked := range map[string]bool{
			"price": ask(click, page, dearer), "page": ask(click, page+"/2", pay), "session": ask(elsewhere, page, pay), "command": ask(script, page, pay),
		} {
			if !asked {
				t.Errorf("another %s passed with the approval", name)
			}
		}
		if ask(click, page, pay) {
			t.Error("the approval was lost")
		}

		ask(click, page, pay)
		b.Decline(tab, b.control.holds.GetUntracked()[tab].ID)
		if !ask(click, page, pay) {
			t.Error("a declined payment went through")
		}
		approve()
		for g := range b.control.grants {
			b.control.grants[g] = time.Now().Add(-paymentGrantFor)
		}
		if !ask(click, page, pay) {
			t.Error("an old approval still pays")
		}
		b.TakeOver(tab)
		if !b.userTookOver(tab) {
			t.Error("the user cannot pay themselves")
		}
	})
	app.Settle()
}

func TestKeysThatPress(t *testing.T) {
	for key, want := range map[string]bool{"Enter": true, "Control+Enter": true, " ": true, "Space": true, "Return": true, "Tab": false, "a": false, "+": false, "Escape": false} {
		if got := pressesControl(key); got != want {
			t.Errorf("pressesControl(%q) = %v", key, got)
		}
	}
}
