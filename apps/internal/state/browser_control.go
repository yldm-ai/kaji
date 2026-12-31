package state

import (
	"fmt"
	"maps"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/daemon/agents/browserauto"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// BrowserHoldKind says why a tab waits for the user.
type BrowserHoldKind int

const (
	// BrowserHoldTaken is a tab the user took over by themselves.
	BrowserHoldTaken BrowserHoldKind = iota
	// BrowserHoldAsked is a tab a session gave to the user for a step.
	BrowserHoldAsked
	// BrowserHoldPayment is a tab where a session is about to pay.
	BrowserHoldPayment
)

// BrowserHold keeps the sessions' commands from a tab until the user has decided.
type BrowserHold struct {
	// ID tells one hold of a tab from the next, so that a press never decides about another one than it was meant for.
	ID        int
	Kind      BrowserHoldKind
	SessionID string
	// Reason is what a session asks the user to do.
	Reason  string
	Payment browserauto.Payment
	grant   paymentGrant
}

// paymentGrant is the one step an approval is for: another price, page, control or session needs another one.
type paymentGrant struct {
	session, tab, url, command string
	payment                    browserauto.Payment
}

// paymentGrantFor is how long an approval waits for the session to go on.
const paymentGrantFor = 5 * time.Minute

// browserControl is who may act in the tabs. Its maps are keyed by tab ID and touched only on the UI goroutine.
type browserControl struct {
	holds *core.Signal[map[string]BrowserHold]
	seq   int
	// outcomes are how the last hold of a tab ended, until its session has heard it.
	outcomes map[string]string
	waiters  map[string][]chan string
	// grants are the approved payments and when each was approved.
	grants map[paymentGrant]time.Time
}

func newBrowserControl(cx *core.Scope) browserControl {
	return browserControl{
		holds:    core.NewSignalFunc(cx, map[string]BrowserHold{}, nil),
		outcomes: map[string]string{},
		waiters:  map[string][]chan string{},
		grants:   map[paymentGrant]time.Time{},
	}
}

// Hold returns what a tab waits for the user for (tracked).
func (b *BrowserState) Hold(tabID string) (BrowserHold, bool) {
	h, ok := b.control.holds.Get()[tabID]
	return h, ok
}

// CanTakeOver reports whether nothing holds a tab that a session opened or works in, so that taking it over means something (tracked).
func (b *BrowserState) CanTakeOver(tabID string) bool {
	if _, held := b.Hold(tabID); held {
		return false
	}
	for _, use := range b.uses.Get() {
		if use.tab == tabID {
			return true
		}
	}
	for _, t := range b.Tabs.Get() {
		if t.ID == tabID {
			return t.BySession
		}
	}
	return false
}

// TakeOver gives a tab to the user until GiveBack, also one with a payment to decide about, which they then make or leave themselves.
func (b *BrowserState) TakeOver(tabID string) {
	if _, ok := b.Tab(tabID); ok {
		b.hold(tabID, BrowserHold{Kind: BrowserHoldTaken})
	}
}

// GiveBack ends the hold with this ID: the sessions may go on in the tab.
func (b *BrowserState) GiveBack(tabID string, holdID int) {
	if h, ok := b.heldAs(tabID, holdID); ok && h.Kind != BrowserHoldPayment {
		b.release(tabID, protocol.BrowserUserDone)
	}
}

// Decline ends the hold with this ID without what the session wanted.
func (b *BrowserState) Decline(tabID string, holdID int) {
	if _, ok := b.heldAs(tabID, holdID); ok {
		b.release(tabID, protocol.BrowserUserDeclined)
	}
}

// ApprovePayment lets the session take the step that the hold with this ID is about, once.
func (b *BrowserState) ApprovePayment(tabID string, holdID int) {
	if h, ok := b.heldAs(tabID, holdID); ok && h.Kind == BrowserHoldPayment {
		b.control.grants[h.grant] = time.Now()
		b.release(tabID, protocol.BrowserUserApproved)
	}
}

func (b *BrowserState) heldAs(tabID string, holdID int) (BrowserHold, bool) {
	h, ok := b.control.holds.GetUntracked()[tabID]
	return h, ok && h.ID == holdID
}

func (b *BrowserState) hold(tabID string, h BrowserHold) {
	c := &b.control
	c.seq++
	h.ID = c.seq
	delete(c.outcomes, tabID)
	c.holds.Update(func(m map[string]BrowserHold) map[string]BrowserHold {
		next := maps.Clone(m)
		next[tabID] = h
		return next
	})
	if h.Kind == BrowserHoldTaken {
		return
	}
	// The small view leads to the page, also after the user closed it.
	if use, ok := b.uses.GetUntracked()[h.SessionID]; ok && use.tab == tabID && use.hidden {
		use.hidden = false
		b.setUse(h.SessionID, use)
	}
	b.tellHold(h)
}

// tellHold says outside the Browser pane that a tab waits for the user.
func (b *BrowserState) tellHold(h BrowserHold) {
	cx := b.app.Scope
	title, body := locales.BrowserControlAskedTitle(cx), h.Reason
	if h.Kind == BrowserHoldPayment {
		title, body = locales.BrowserPayTitle(cx, h.Payment.Host), h.Payment.Amount
	}
	if h.SessionID == "" {
		b.app.NotifyInfo(title)
		return
	}
	if a := core.Untracked(cx, func() *protocol.SessionSnapshot { return b.app.Session(h.SessionID) }); a != nil && a.Title != "" {
		title += " · " + a.Title
	}
	if b.app.NotificationPreferences().ShouldDeliver(protocol.NotificationKind{Kind: "session", Reason: protocol.AttentionPermission}) {
		b.app.showNotification(core.Notification{ID: protocol.SessionNotificationID(h.SessionID), Title: title, Body: body}, nil)
	}
}

func (b *BrowserState) release(tabID, outcome string) {
	c := &b.control
	c.holds.Update(func(m map[string]BrowserHold) map[string]BrowserHold {
		next := maps.Clone(m)
		delete(next, tabID)
		return next
	})
	waiting := c.waiters[tabID]
	delete(c.waiters, tabID)
	if len(waiting) == 0 {
		c.outcomes[tabID] = outcome
	}
	for _, ch := range waiting {
		ch <- outcome
	}
}

// dropControl forgets a tab that is gone.
func (b *BrowserState) dropControl(tabID string) {
	b.release(tabID, "")
	delete(b.control.outcomes, tabID)
	maps.DeleteFunc(b.control.grants, func(g paymentGrant, _ time.Time) bool { return g.tab == tabID })
}

// awaitUser returns where the outcome of a tab's hold arrives: at once when nothing waits for the user any more, and "" when the tab closes.
func (b *BrowserState) awaitUser(tabID string) chan string {
	c := &b.control
	ch := make(chan string, 1)
	if _, held := c.holds.GetUntracked()[tabID]; held {
		c.waiters[tabID] = append(c.waiters[tabID], ch)
		return ch
	}
	outcome, ended := c.outcomes[tabID]
	if !ended {
		outcome = protocol.BrowserUserNone
	}
	delete(c.outcomes, tabID)
	ch <- outcome
	return ch
}

// stopAwaiting ends a wait. The outcome that came just then is kept for the next one.
func (b *BrowserState) stopAwaiting(tabID string, ch chan string) string {
	list := b.control.waiters[tabID]
	for i := range list {
		if list[i] == ch {
			b.control.waiters[tabID] = append(list[:i:i], list[i+1:]...)
			return protocol.BrowserUserWaiting
		}
	}
	return <-ch
}

// answerUserCommand runs hand_over and wait_for_user.
func (b *BrowserState) answerUserCommand(req protocol.BrowserAutomationRequest, tab BrowserTab) {
	cmd := req.Command
	if h, held := b.control.holds.GetUntracked()[tab.ID]; cmd.Command == protocol.BrowserCmdHandOver && (!held || h.Kind == BrowserHoldPayment) {
		if held {
			b.reply(protocol.BrowserFailure(req.RequestID, protocol.BrowserErrApproval, "A payment in this tab waits for the user's approval. Call browser_wait_for_user first.", false))
			return
		}
		b.hold(tab.ID, BrowserHold{Kind: BrowserHoldAsked, SessionID: req.SessionID, Reason: cmd.Text})
	}
	ch := b.awaitUser(tab.ID)
	go func() {
		var outcome string
		select {
		case outcome = <-ch:
		case <-time.After(protocol.BrowserUserWaitMs * time.Millisecond):
			var answered bool
			if outcome, answered = onUI(b, time.Second, func() string { return b.stopAwaiting(tab.ID, ch) }); !answered {
				outcome = protocol.BrowserUserWaiting
			}
		}
		if outcome == "" {
			b.reply(protocol.BrowserFailure(req.RequestID, protocol.BrowserErrTabClosed, "Browser tab "+tab.ID+" has been closed", false))
			return
		}
		b.reply(protocol.BrowserSuccess(req.RequestID, protocol.BrowserAutomationResult{Command: cmd.Command, BrowserID: tab.ID, Outcome: outcome}))
	}()
}

// refusal answers a command that the hold of its tab keeps out, nil when it may run (untracked). While the user is at the page nothing reads it either: it can show a password or a card. While a payment waits, only what would change the page the user decides about is kept out.
func (b *BrowserState) refusal(req protocol.BrowserAutomationRequest) *protocol.BrowserAutomationResponse {
	h, held := b.control.holds.GetUntracked()[req.Command.BrowserID]
	if !held {
		return nil
	}
	if h.Kind == BrowserHoldPayment {
		switch req.Command.Command {
		case protocol.BrowserCmdSnapshot, protocol.BrowserCmdWait, protocol.BrowserCmdScreenshot, protocol.BrowserCmdLogs, protocol.BrowserCmdScroll:
			return nil
		}
		f := protocol.BrowserFailure(req.RequestID, protocol.BrowserErrApproval, "A payment in this tab waits for the user's approval. Call browser_wait_for_user with this browserId.", false)
		return &f
	}
	f := protocol.BrowserFailure(req.RequestID, protocol.BrowserErrUserControl, "The user has control of this tab, so the command did not run. Call browser_wait_for_user with this browserId until they give it back.", false)
	return &f
}

// userTookOver reports whether the user is at the page (untracked).
func (b *BrowserState) userTookOver(tabID string) bool {
	h, held := b.control.holds.GetUntracked()[tabID]
	return held && h.Kind != BrowserHoldPayment
}

// AskToPay answers a command whose step would pay, nil when the user has approved it, which is used up with that.
func (b *BrowserState) AskToPay(req protocol.BrowserAutomationRequest, page string, p browserauto.Payment) *protocol.BrowserAutomationResponse {
	tab, ok := b.Tab(req.Command.BrowserID)
	if !ok {
		f := protocol.BrowserFailure(req.RequestID, protocol.BrowserErrTabClosed, "Browser tab "+req.Command.BrowserID+" has been closed", false)
		return &f
	}
	command := req.Command.Command
	if command == protocol.BrowserCmdEvaluate {
		// What a script does stands nowhere else.
		command += "\n" + req.Command.Ref + "\n" + req.Command.Function
	}
	g := paymentGrant{session: req.SessionID, tab: tab.ID, url: page, command: command, payment: p}
	at, approved := b.control.grants[g]
	delete(b.control.grants, g)
	if approved && time.Since(at) < paymentGrantFor {
		return nil
	}
	b.hold(tab.ID, BrowserHold{Kind: BrowserHoldPayment, SessionID: req.SessionID, Payment: p, grant: g})
	what := "This step"
	if p.Label != "" {
		what = fmt.Sprintf("Pressing %q", p.Label)
	}
	f := protocol.BrowserFailure(req.RequestID, protocol.BrowserErrApproval, what+" would pay at "+p.Host+", so it did not run and the user is asked first. Call browser_wait_for_user with this browserId. When the outcome is approved, repeat this command once; otherwise leave it.", false)
	return &f
}

// guard is the last check before a command acts on its page: whether the user has taken the tab over meanwhile, and whether the step would pay. script finds out about the element, "" for a command that cannot pay. A page that does not answer is not acted on.
func (b *BrowserState) guard(req protocol.BrowserAutomationRequest, script string) *protocol.BrowserAutomationResponse {
	fail := func(code, msg string) *protocol.BrowserAutomationResponse {
		f := protocol.BrowserFailure(req.RequestID, code, msg, false)
		return &f
	}
	var facts browserauto.PaymentFacts
	if script != "" {
		if err := b.evalInto(req.Command.BrowserID, script, 3*time.Second, &facts); err != nil {
			return fail(protocol.BrowserErrUnknown, "The command did not run, because Kaji could not check whether it pays: "+err.Error())
		}
		if !facts.OK {
			return fail(protocol.BrowserErrStaleRef, browserauto.StaleRefMessage(req.Command.Ref))
		}
	}
	resp, answered := onUI(b, time.Second, func() *protocol.BrowserAutomationResponse {
		if f := b.refusal(req); f != nil || script == "" {
			return f
		}
		if p, pays := browserauto.PaymentOf(b.PageURL(req.Command.BrowserID, facts.URL), facts, req.Command.Command == protocol.BrowserCmdEvaluate); pays {
			return b.AskToPay(req, facts.URL, p)
		}
		return nil
	})
	if !answered {
		return fail(protocol.BrowserErrUnknown, "The command did not run, because the app was busy.")
	}
	return resp
}
