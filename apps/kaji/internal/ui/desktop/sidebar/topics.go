package sidebar

import (
	"slices"

	"github.com/nsgo-dev/nsgo/base/dragdrop"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// topicDrop makes group, the header and the rows of a topic, take the workspaces that are dragged to it from another one.
func topicDrop(cx *core.Scope, app *state.AppState, item func() state.SidebarSection, group core.View) core.Node {
	colors := ui.ColorsOf(cx)
	over := core.NewSignal(cx, false)
	group.Style.CornerRadius = 6
	group.StyleFunc = func() core.Style {
		if !over.Get() {
			return core.Style{}
		}
		return core.Style{Background: ui.Alpha(colors.Accent(), 0.14)}
	}
	section := func() state.SidebarSection { return core.Untracked(cx, item) }
	return dragdrop.Target{
		Accept: func(data any) bool {
			row, ok := data.(state.SessionRefDrag)
			return ok && !slices.ContainsFunc(section().Workspaces, func(w protocol.Workspace) bool { return w.ID == row.WorkspaceID })
		},
		OnEnter: func(dragdrop.Event) { over.Set(true) },
		OnLeave: func(dragdrop.Event) { over.Set(false) },
		OnDrop: func(e dragdrop.Event) {
			over.Set(false)
			if row, ok := e.Data.(state.SessionRefDrag); ok {
				app.Topics.Drop(section().Name, row.WorkspaceID)
			}
		},
		View: group,
	}
}
