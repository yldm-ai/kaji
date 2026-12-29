package workspace

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
)

// sessionNeedsCallout says over a conversation that came to a stop what it needs from the user.
func sessionNeedsCallout(cx *core.Scope, app *state.AppState) core.Node {
	text := core.NewMemo(cx, func() string { return workspace.NeedsText(cx, app.SelectedSession()) }).Get
	return core.Show{When: func() bool { return text() != "" }, Then: func(cx *core.Scope) core.Node {
		colors := ui.ColorsOf(cx)
		return core.View{
			TestID: "session-needs-callout",
			Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Padding: core.Symmetric(10, 19), Borders: core.Edges{Bottom: 1}, FlexShrink: core.NoShrink},
			StyleFunc: func() core.Style {
				return core.Style{Background: colors.Inset(), BorderColors: core.EdgeColors{Bottom: colors.Line()}}
			},
			Children: []core.Node{
				theme.Icon(lucide.MessageCircleQuestionMark, 13, func() core.Color { return theme.StatusWarning(cx.Dark()) }),
				core.Text{ContentFunc: text, MaxLines: 3,
					Style: core.Style{FontSize: 12, MinWidth: core.Pt(0), FlexShrink: core.Shrink(1)}, StyleFunc: theme.Colored(colors.Text)},
			},
		}
	}}
}
