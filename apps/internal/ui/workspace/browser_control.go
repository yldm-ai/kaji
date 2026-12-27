package workspace

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// BrowserControl stands over the page of the shown tab while it waits for the user: for a step a session asked for, a payment to decide about, or until they give back what they took over. It says who asks and leaves the page usable.
func BrowserControl(cx *core.Scope, app *state.AppState, tabID func() string) core.Node {
	br := app.Browser
	held := func() []state.BrowserHold {
		if h, ok := br.Hold(tabID()); ok {
			return []state.BrowserHold{h}
		}
		return nil
	}
	// Another hold is another question, whose buttons must not take the press meant for the one before.
	return core.Each(held, func(h state.BrowserHold) int { return h.ID }, func(cx *core.Scope, item func() state.BrowserHold, _ func() int) core.Node {
		colors := ui.ColorsOf(cx)
		h, id := core.Untracked(cx, item), core.Untracked(cx, tabID)
		action := func(testID string, text func(*core.Scope) string, variant ui.ButtonVariant, press func()) core.Node {
			return motion.Action{TestID: testID, TextFunc: func() string { return text(cx) }, Variant: variant, Size: ui.SizeSmall, OnPress: press}
		}
		takeOver := action("browser-take-over", func(cx *core.Scope) string { return locales.BrowserControlTake(cx) }, ui.ButtonOutline, func() { br.TakeOver(id) })
		giveBack := func(text func(*core.Scope) string) core.Node {
			return action("browser-give-back", text, ui.ButtonPrimary, func() { br.GiveBack(id, h.ID) })
		}
		decline := action("browser-decline", func(cx *core.Scope) string { return locales.BrowserControlDecline(cx) }, ui.ButtonOutline, func() { br.Decline(id, h.ID) })

		icon, title, detail := lucide.Hand, func() string { return locales.BrowserControlTaken(cx) }, func() string { return locales.BrowserControlTakenDetail(cx) }
		buttons := []core.Node{giveBack(func(cx *core.Scope) string { return locales.BrowserControlGiveBack(cx) })}
		switch h.Kind {
		case state.BrowserHoldAsked:
			title = func() string { return browserAsker(app, h.SessionID, locales.BrowserControlAskedTitle(cx)) }
			detail = func() string { return h.Reason }
			buttons = []core.Node{decline, giveBack(func(cx *core.Scope) string { return locales.BrowserControlDone(cx) })}
		case state.BrowserHoldPayment:
			icon = lucide.CreditCard
			title = func() string { return browserAsker(app, h.SessionID, locales.BrowserPayTitle(cx, h.Payment.Host)) }
			detail = func() string { return browserPayDetail(cx, h) }
			buttons = []core.Node{takeOver, decline, action("browser-pay-approve", func(cx *core.Scope) string { return locales.BrowserPayApprove(cx) }, ui.ButtonPrimary, func() { br.ApprovePayment(id, h.ID) })}
		}
		line := func(text func() string, size core.Points, weight core.FontWeight, color func() core.Color) core.Node {
			return core.Text{ContentFunc: text, MaxLines: 3, Style: core.Style{FontSize: size, FontWeight: weight}, StyleFunc: theme.Colored(color)}
		}
		return core.View{
			TestID: "browser-control",
			Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Wrap: core.Wrap, Gap: 10, Padding: core.Symmetric(8, 12), Borders: core.Edges{Bottom: 1}, FlexShrink: core.NoShrink},
			StyleFunc: func() core.Style {
				return core.Style{Background: colors.Inset(), BorderColors: core.EdgeColors{Bottom: colors.Accent()}}
			},
			Children: []core.Node{
				theme.Icon(icon, 16, colors.Accent),
				core.View{Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), FlexBasis: core.Pt(200), MinWidth: core.Pt(0), Gap: 2}, Children: []core.Node{
					line(title, 12.5, ui.Semibold, colors.Text),
					line(detail, 12, ui.Regular, colors.Muted),
				}},
				core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Wrap: core.Wrap, Gap: 6}, Children: buttons},
			},
		}
	})
}

// browserAsker puts the title of the session that asks behind text (tracked).
func browserAsker(app *state.AppState, sessionID, text string) string {
	if a := app.Session(sessionID); a != nil && a.Title != "" {
		return text + " · " + a.Title
	}
	return text
}

// browserPayDetail quotes what the page says about the payment.
func browserPayDetail(cx *core.Scope, h state.BrowserHold) string {
	what := locales.BrowserPayStep(cx)
	if h.Payment.Label != "" {
		what = locales.BrowserPayPress(cx, h.Payment.Label)
	}
	if h.Payment.Amount == "" {
		return what + " " + locales.BrowserPayNoAmount(cx)
	}
	return what + " " + locales.BrowserPayAmount(cx, h.Payment.Amount)
}
