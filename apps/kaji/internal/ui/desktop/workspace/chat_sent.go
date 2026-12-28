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

// messageHeld is the message above a composer that goes once its files have arrived, with a button that takes it back.
func messageHeld(cx *core.Scope, app *state.AppState, sessionID func() string) core.Node {
	held := func() state.HeldMessage { m, _ := app.Chat.HeldInSession(sessionID()); return m }
	return core.Show{When: func() bool { _, ok := app.Chat.HeldInSession(sessionID()); return ok }, Then: func(cx *core.Scope) core.Node {
		colors := ui.ColorsOf(cx)
		return core.View{TestID: "message-held", Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Edges{Top: 4, Right: 4, Bottom: 4, Left: 10}}, Children: []core.Node{
			theme.Icon(lucide.Paperclip, 13, colors.Muted),
			core.Text{ContentFunc: func() string { return held().Line() }, MaxLines: 1, Style: core.Style{FontSize: 13, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, StyleFunc: theme.Colored(colors.Text)},
			core.Text{ContentFunc: func() string { return locales.ComposerHeld(cx, held().Files) }, MaxLines: 1, Style: core.Style{FontSize: 12, FlexGrow: 1, FlexShrink: core.NoShrink}, StyleFunc: theme.Colored(colors.Muted)},
			motion.Action{TestID: "message-held-back", Variant: ui.ButtonGhost, Size: ui.SizeSmall, TextFunc: func() string { return locales.ComposerHeldBack(cx) }, OnPress: func() { app.Chat.TakeBackHeldInSession(core.Untracked(cx, sessionID)) }},
		}}
	}}
}

// messageEditing says above a composer that it changes a sent message, and what sending does.
func messageEditing(cx *core.Scope, app *state.AppState, sessionID func() string) core.Node {
	return core.Show{When: func() bool { return app.Chat.EditingMessage(sessionID()) }, Then: func(cx *core.Scope) core.Node {
		colors := ui.ColorsOf(cx)
		return core.View{TestID: "message-editing", Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Edges{Top: 4, Right: 4, Bottom: 4, Left: 10}}, Children: []core.Node{
			theme.Icon(lucide.Pencil, 13, colors.Muted),
			core.Text{ContentFunc: func() string { return locales.MessageEditing(cx) }, Style: core.Style{FontSize: 12, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, StyleFunc: theme.Colored(colors.Muted)},
			motion.Action{TestID: "message-edit-cancel", Variant: ui.ButtonGhost, Size: ui.SizeSmall, TextFunc: func() string { return locales.ActionCancel(cx) }, OnPress: func() { app.Chat.CancelEdit(core.Untracked(cx, sessionID)) }},
		}}
	}}
}
