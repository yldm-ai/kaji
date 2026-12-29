package workspace

import (
	"context"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// The live directory omits archived sessions. Read only this draft's workspace without adding history to the active directory.
func workspaceHistory(cx *core.Scope, app *state.AppState) *core.Resource[[]protocol.SessionSnapshot] {
	type request struct {
		client    *client.Client
		workspace string
	}
	return core.NewResource(cx, func() (request, bool) {
		app.ActiveHostID.Get()
		app.ConnGen.Get()
		ws := app.SelectedWorkspaceID.Get()
		if ws == "" || app.SelectedSessionID.Get() != "" || app.ConnStatus.Get() != "connected" {
			return request{}, false
		}
		cl := app.Client()
		return request{cl, ws}, cl != nil
	}, func(ctx context.Context, q request, _ core.ResourceInfo) ([]protocol.SessionSnapshot, error) {
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		return q.client.ListSessions(ctx, q.workspace, true)
	})
}

// sessionArchivedCallout says over an archived conversation that it is one, and takes it back into the lists or deletes it for good.
func sessionArchivedCallout(cx *core.Scope, app *state.AppState) core.Node {
	archived := core.NewMemo(cx, app.SelectedSessionArchived).Get
	return core.Show{When: archived, Then: func(cx *core.Scope) core.Node {
		colors := ui.ColorsOf(cx)
		asked := core.NewSignal[*protocol.SessionSnapshot](cx, nil)
		return core.View{
			TestID: "session-archived-callout",
			Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Padding: core.Symmetric(5, 12), Borders: core.Edges{Bottom: 1}, FlexShrink: core.NoShrink},
			StyleFunc: func() core.Style {
				return core.Style{Background: colors.Inset(), BorderColors: core.EdgeColors{Bottom: colors.Line()}}
			},
			Children: []core.Node{
				core.View{
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Gap: 6, Padding: core.Symmetric(5, 7)},
					Children: []core.Node{
						theme.Icon(lucide.Archive, 13, colors.Muted),
						core.Text{ContentFunc: func() string { return workspace.ArchivedText(cx, app.SelectedSession()) }, MaxLines: 1,
							Style: core.Style{FontSize: 12, MinWidth: core.Pt(0), FlexShrink: core.Shrink(1)}, StyleFunc: theme.Colored(colors.Text)},
					},
				},
				motion.Action{
					TestID:   "session-restore",
					TextFunc: func() string { return locales.SessionRestore(cx) },
					Icon:     lucide.ArchiveRestore,
					Variant:  ui.ButtonGhost,
					Size:     ui.SizeSmall,
					OnPress:  func() { app.RestoreSession(app.SelectedSessionID.GetUntracked()) },
				},
				motion.Action{
					TestID:   "session-delete",
					TextFunc: func() string { return locales.SessionDelete(cx) },
					Icon:     lucide.Trash,
					Variant:  ui.ButtonGhost,
					Size:     ui.SizeSmall,
					OnPress:  func() { asked.Set(core.Untracked(cx, app.SelectedSession)) },
				},
				sessionDeleteDialog(cx, app, asked),
			},
		}
	}}
}

// sessionDeleteDialog asks before the conversation in asked is deleted, because nothing brings it back.
func sessionDeleteDialog(cx *core.Scope, app *state.AppState, asked *core.Signal[*protocol.SessionSnapshot]) core.Node {
	var last string
	title := func() string {
		if a := asked.Get(); a != nil {
			last = locales.SessionDeleteTitle(cx, a.Title)
		}
		return last
	}
	return motion.AlertDialog{
		TestID:          "session-delete-dialog",
		Open:            func() bool { return asked.Get() != nil },
		TitleFunc:       title,
		DescriptionFunc: func() string { return locales.SessionDeleteDetail(cx) },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				asked.Set(nil)
			}
		},
		Actions: []ui.AlertAction{
			{TestID: "session-delete-cancel", TextFunc: func() string { return locales.ActionCancel(cx) }, Role: core.AlertCancel, Variant: ui.ButtonGhost, OnPress: func() { asked.Set(nil) }},
			{TestID: "session-delete-confirm", TextFunc: func() string { return locales.SessionDelete(cx) }, Role: core.AlertDestructive, Variant: ui.ButtonDanger, OnPress: func() {
				a := asked.GetUntracked()
				asked.Set(nil)
				if a != nil {
					app.DeleteSession(a.ID)
				}
			}},
		},
	}
}
