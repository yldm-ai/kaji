package phone

import (
	"cmp"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/portraits"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A row of the Control list shows the same way wherever it is named: in the list, on a card, in the conversation's header and on the next one's button.

// RowName is who works: a person or a bot by name, and a session by its task.
func RowName(r state.ControlRow) string {
	return RowNamePtr(&r)
}

// RowNamePtr is RowName taking a pointer to avoid copying large ControlRow values in hot loops.
func RowNamePtr(r *state.ControlRow) string {
	if r.Staff.Name != "" {
		return r.Staff.Name
	}
	return cmp.Or(r.Bot.Name, taskOfPtr(r))
}

// RowWork is what a person or a bot works on, "" for a session, whose name says it.
func RowWork(r state.ControlRow) string {
	return RowWorkPtr(&r)
}

// RowWorkPtr is RowWork taking a pointer to avoid copying large ControlRow values in hot loops.
func RowWorkPtr(r *state.ControlRow) string {
	if r.Staff.Name == "" && r.Bot.Name == "" {
		return ""
	}
	work := taskOfPtr(r)
	// The host names a direct bot session "Name (@handle)". The row already shows the name.
	if r.Bot.Handle != "" && r.Mission.Title == "" && !r.Workspace.UserTitled() && RowNamePtr(r) == r.Bot.Name && work == r.Session.Title && work == r.Bot.Name+" (@"+r.Bot.Handle+")" {
		return "@" + r.Bot.Handle
	}
	return work
}

func taskOfPtr(r *state.ControlRow) string {
	return cmp.Or(r.Mission.Title, state.WorkTitle(r.Workspace, r.Session.Title), r.Workspace.ID, r.Mission.ID)
}

// SpaceWork names what is worked on in w: its title, or its session's while w still has the branch or folder it opened with as its title, which every conversation on that branch shares.
func SpaceWork(w protocol.Workspace, a protocol.SessionSnapshot) string {
	return state.WorkTitle(w, a.Title)
}

// SpaceName is what a list calls workspace w of the active host, the same as its conversation does (tracked).
func SpaceName(app *state.AppState, w protocol.Workspace) string {
	if r, ok := app.Control.MainWorkspaceRow(w.ID); ok {
		return cmp.Or(SpaceWork(w, r.Session), w.ID)
	}
	return w.Title
}

// RowPlace is where the row's work is: its project, or the other computer it runs on (tracked).
func RowPlace(app *state.AppState, r state.ControlRow) string {
	return RowPlacePtr(app, &r)
}

// RowPlacePtr is RowPlace taking a pointer to avoid copying large ControlRow values in hot loops.
func RowPlacePtr(app *state.AppState, r *state.ControlRow) string {
	if r.HostID != "" {
		return app.RemoteHostName(r.HostID)
	}
	return ProjectName(app, r.Workspace.ProjectID)
}

// ProjectName is the name of project id on the active host, "" for none (tracked).
func ProjectName(app *state.AppState, id string) string {
	return app.ProjectName(id)
}

// RowBadge is what r's avatar says about it.
func RowBadge(r state.ControlRow) Badge {
	switch r.Kind {
	case state.AttentionPermission:
		return Approve
	case state.AttentionQuestion:
		return Question
	case state.AttentionFailed:
		return Failed
	case state.AttentionWorking, state.AttentionUsageLimited:
		return Working
	}
	return NoBadge
}

// RowAvatar is the portrait of a person or a bot, or a session's tile, with r's badge.
func RowAvatar(cx *core.Scope, app *state.AppState, row func() state.ControlRow, size core.Points, behind func() core.Color) core.Node {
	someone := core.NewMemo(cx, func() bool { r := row(); return r.Staff.Name != "" || r.Bot.Name != "" }).Get
	badge := func() Badge { return RowBadge(row()) }
	return core.Show{When: someone, Then: func(*core.Scope) core.Node {
		return FaceAvatar{Face: func() string {
			if r := row(); r.Staff.Name == "" {
				return portraits.BotFace(app, r.Bot)
			}
			return portraits.Face(row().Staff)
		}, Size: size, Badge: badge, Behind: behind}
	}, Else: func(*core.Scope) core.Node {
		provider := func() string { return row().Session.Provider }
		return TileAvatar{Project: func() string { r := row(); return cmp.Or(r.Workspace.ProjectID, RowPlace(app, r)) }, Provider: provider, Extends: func() string { return app.ProviderExtends(provider()) }, Size: size, Badge: badge, Behind: behind}
	}}
}
