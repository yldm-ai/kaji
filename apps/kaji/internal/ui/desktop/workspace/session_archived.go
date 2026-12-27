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

// sessionArchivedCallout says over an archived conversation that it is one, and takes it back into the lists.
func sessionArchivedCallout(cx *core.Scope, app *state.AppState) core.Node {
	archived := core.NewMemo(cx, app.SelectedSessionArchived).Get
	return core.Show{When: archived, Then: func(cx *core.Scope) core.Node {
		colors := ui.ColorsOf(cx)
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
						core.Text{ContentFunc: func() string { return locales.SessionIsArchived(cx) }, MaxLines: 1,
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
			},
		}
	}}
}
