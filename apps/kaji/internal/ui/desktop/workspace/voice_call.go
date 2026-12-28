package workspace

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

const (
	callPanelWidth core.Points = 264
	// callPanelRight leaves the rail of tools at the window's edge free.
	callPanelRight core.Points = 48
	callAvatar     core.Points = 104
)

// callButton calls the agent of the session on screen, or hangs up while it is on the line.
func callButton(cx *core.Scope, app *state.AppState) core.Node {
	call := app.Call
	onLine := func() bool {
		id := call.SessionID.Get()
		return id != "" && id == app.SelectedSessionID.Get()
	}
	return core.Show{When: func() bool { return app.SelectedSession() != nil && call.Available() }, Then: func(cx *core.Scope) core.Node {
		return motion.IconButton{
			TestID:   "btn-call",
			Icon:     lucide.Phone,
			Size:     26,
			Selected: onLine,
			LabelFunc: func() string {
				if onLine() {
					return locales.CallHangUp(cx)
				}
				return locales.CallStart(cx)
			},
			OnPress: func() {
				if core.Untracked(cx, onLine) {
					call.HangUp()
				} else {
					call.Start(app.SelectedSessionID.GetUntracked())
				}
			},
		}
	}}
}

// CallPanel is the voice call: who is on the line, what is being said, and the speaker, the microphone and hanging up. It floats over the corner of the window, so the conversation and the rest of the app stay in use. below is the height of what it leaves free at the top of the window.
func CallPanel(cx *core.Scope, app *state.AppState, below func() core.Points) core.Node {
	call := app.Call
	return core.Show{When: func() bool { return call.SessionID.Get() != "" }, Then: func(cx *core.Scope) core.Node {
		colors := ui.ColorsOf(cx)
		name := func() string { return workspace.CallName(app) }
		return core.View{
			TestID:    "call-panel",
			Role:      core.RoleGroup,
			LabelFunc: func() string { return locales.CallPanel(cx, name()) },
			Style: core.Style{Position: core.Absolute, Right: core.Pt(callPanelRight), Width: core.Pt(callPanelWidth), ZIndex: 40, AlignItems: core.AlignCenter, Padding: core.Edges{Top: 16, Right: 14, Bottom: 20, Left: 14},
				CornerRadius: 22, BorderWidth: 1, Shadows: []core.BoxShadow{ui.Shadow(0, 12, 36, 0, core.RGBA(0, .22))}},
			StyleFunc: func() core.Style {
				return core.Style{Top: core.Pt(below() + 10), Background: colors.Raised(), BorderColor: colors.Border()}
			},
			Children: []core.Node{
				motion.Button{
					TestID:    "call-name",
					LabelFunc: name,
					OnPress:   func(core.PressEvent) { app.OpenSession(call.SessionID.GetUntracked()) },
					Style:     core.Style{MaxWidth: core.Pct(100), Padding: core.Symmetric(3, 8), CornerRadius: 8},
					Children:  []core.Node{core.Text{ContentFunc: name, MaxLines: 1, Style: core.Style{FontSize: 15, FontWeight: ui.Semibold, TextAlign: core.TextAlignCenter}, StyleFunc: theme.Colored(colors.Text)}},
				},
				workspace.CallStatus(cx, app, 12.5),
				workspace.CallFace(cx, app, callAvatar),
				// The room for three lines is always there, so the buttons stay where they are.
				core.View{Style: core.Style{Width: core.Pct(100), Height: core.Pt(57), JustifyContent: core.JustifyCenter}, Children: []core.Node{workspace.CallCaption(cx, app, 13, 19, 3)}},
				core.View{Style: core.Style{Margin: core.Edges{Top: 14}}, Children: []core.Node{workspace.CallKeys(cx, app, 52, 22)}},
			},
		}
	}}
}
