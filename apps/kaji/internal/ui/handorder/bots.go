package handorder

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Bot is view, a bot in a list of them, which can be dragged to another place or moved with the menu it opens. A host that keeps no order leaves view as it is.
func Bot(cx *core.Scope, app *state.AppState, list string, bot func() protocol.Bot, style core.Style, view func() core.Node) core.Node {
	row := botRow(cx, app, list, bot, app.Bots.SortedIDs)
	return core.Show{When: app.Bots.CanOrder, Then: func(cx *core.Scope) core.Node {
		return row.Menu(cx, style, row.Drop(cx, core.View{Style: core.Style{CornerRadius: 8, MinWidth: core.Pt(0)}, Children: []core.Node{
			row.Drag(core.View{TestID: list + "-drag-" + row.ID, Style: core.Style{MinWidth: core.Pt(0)}, Children: []core.Node{view()}}),
		}}))
	}, Else: func(*core.Scope) core.Node { return view() }}
}

// PhoneBot is view, a bot in a list on a phone, where holding it opens the menu. ids are the bots of the list in order (tracked).
func PhoneBot(cx *core.Scope, app *state.AppState, list string, bot func() protocol.Bot, ids func() []string, view func() core.Node) core.Node {
	row := botRow(cx, app, list, bot, ids)
	return core.Show{When: app.Bots.CanOrder, Then: func(cx *core.Scope) core.Node {
		return row.Menu(cx, core.Style{}, view())
	}, Else: func(*core.Scope) core.Node { return view() }}
}

func botRow(cx *core.Scope, app *state.AppState, list string, bot func() protocol.Bot, ids func() []string) Row {
	return Row{List: list, ID: core.Untracked(cx, bot).ID, Text: func() string { return bot().Name }, IDs: ids, Disabled: app.Bots.Ordering.Get, Move: app.Bots.Move}
}
