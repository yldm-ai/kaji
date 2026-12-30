package flow

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/screens"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type reviewKey struct{ host, board, card string }

type reviewDraft struct {
	text    *core.Signal[string]
	sending *core.Signal[bool]
}

// Reviews retains unsent feedback across visits within one Desktop window.
type Reviews map[reviewKey]reviewDraft

type flow struct {
	reviews Reviews
	*state.AppState
	query, focus *core.Signal[string]
	form         *core.Signal[*protocol.BoardCard]
	planning     *core.Signal[bool]
}

func (f *flow) board() protocol.Board       { bd, _ := f.Boards.Current(); return bd }
func (f *flow) cards() []protocol.BoardCard { return f.Boards.Cards(f.board().ID) }
func (f *flow) back() {
	f.focus.Set("")
	f.ActiveNav.Set(state.NavFleet)
	f.ActivePane.Set(state.PaneChat)
}
func (reviews Reviews) Page(cx *core.Scope, app *state.AppState) core.Node {
	motion.Flat.Provide(cx, func() bool { return true })
	f := &flow{AppState: app, reviews: reviews, query: core.NewSignal(cx, ""), focus: core.NewSignal(cx, ""), form: core.NewSignal[*protocol.BoardCard](cx, nil), planning: core.NewSignal(cx, false)}
	boards := app.Boards
	cx.Effect(func() {
		if id := app.SelectedProjID.Get(); id != "" {
			cx.Untrack(func() { boards.ProjectID.Set(id); boards.BoardID.Set("") })
		}
	})
	project := core.NewMemo(cx, boards.CurrentProjectID)
	cx.Effect(func() {
		id := project.Get()
		_ = app.ActiveHostID.Get()
		if id != "" && app.ConnStatus.Get() == "connected" {
			cx.Untrack(func() { boards.Load(id) })
		}
	})
	board := core.NewMemo(cx, func() string { return f.board().ID })
	cx.Effect(func() {
		_ = board.Get()
		_ = app.ActiveHostID.Get()
		cx.Untrack(func() {
			f.focus.Set("")
			f.query.Set("")
			f.form.Set(nil)
			f.planning.Set(false)
		})
	})
	colors := ui.ColorsOf(cx)
	content := core.View{TestID: "flow", Style: ui.FillRest, StyleFunc: func() core.Style { return core.Style{Background: colors.Surface()} }, Children: []core.Node{
		core.Show{When: func() bool { return app.ActiveNav.Get() == state.NavSettings }, Then: func(cx *core.Scope) core.Node {
			return screens.SettingsScreen(cx, app, false)
		}, Else: func(*core.Scope) core.Node {
			return core.Show{When: func() bool { return f.focus.Get() != "" }, Then: f.detail, Else: f.overview}
		}},
		f.cardForm(cx), f.planner(cx),
	}}
	return content
}
