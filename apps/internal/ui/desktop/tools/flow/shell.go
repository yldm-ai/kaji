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

// Board keeps the chosen view and unsent edits across visits within one Muse window, and knows the card whose task is open.
type Board struct {
	reviews    map[reviewKey]reviewDraft
	plans      *core.Signal[map[reviewKey]*publicationDraft]
	publishing *core.Signal[bool]
	card       *core.Signal[string]
}

func NewBoard(cx *core.Scope) *Board {
	return &Board{plans: core.NewSignalFunc(cx, make(map[reviewKey]*publicationDraft), nil), reviews: make(map[reviewKey]reviewDraft), publishing: core.NewSignal(cx, false), card: core.NewSignal(cx, "")}
}

// Keeps reports whether the board shows nav in its own layout, tracked: the settings, and the workspace of the task that is open. A session chosen elsewhere has no place on it.
func (b *Board) Keeps(nav state.NavSection) bool {
	return nav == state.NavSettings || nav == state.NavWorkspace && b.card.Get() != ""
}

type flow struct {
	*Board
	*state.AppState
	query, focus, lane *core.Signal[string]
	publicationFilter  *core.Signal[int]
	form               *core.Signal[*protocol.BoardCard]
	planning           *core.Signal[bool]
	editing            *core.Signal[*protocol.BoardCard]
}

func (f *flow) board() protocol.Board       { bd, _ := f.Boards.Current(); return bd }
func (f *flow) cards() []protocol.BoardCard { return f.Boards.Cards(f.board().ID) }
func (f *flow) clearFilters() {
	f.query.Set("")
	f.lane.Set("")
	f.publicationFilter.Set(allPublications)
}

func (f *flow) back() {
	f.Scope.Batch(func() {
		f.focus.Set("")
		f.ActiveNav.Set(state.NavFleet)
		f.ActivePane.Set(state.PaneChat)
	})
}

func (b *Board) Page(cx *core.Scope, app *state.AppState) core.Node {
	motion.Flat.Provide(cx, func() bool { return true })
	f := &flow{AppState: app, Board: b, editing: core.NewSignal[*protocol.BoardCard](cx, nil), query: core.NewSignal(cx, ""), lane: core.NewSignal(cx, ""), publicationFilter: core.NewSignal(cx, allPublications), focus: b.card, form: core.NewSignal[*protocol.BoardCard](cx, nil), planning: core.NewSignal(cx, false)}
	cx.Cleanup(func() { b.card.Set("") })
	boards := app.Boards
	cx.Effect(func() {
		if id := app.SelectedProjID.Get(); id != "" && id != boards.ProjectID.GetUntracked() {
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
			f.clearFilters()
			f.form.Set(nil)
			f.editing.Set(nil)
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
		f.cardForm(cx), f.planner(cx), f.publicationForm(cx),
	}}
	return content
}
