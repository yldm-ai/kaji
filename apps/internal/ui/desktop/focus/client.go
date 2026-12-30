// Package focus connects a single-purpose desktop surface to the shared daemon, native window and navigation.
package focus

import (
	"github.com/nsgo-dev/nsgo"
	"github.com/nsgo-dev/nsgo/core"
	native "github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/system/applog"
	"github.com/yldm-ai/kaji/apps/internal/ui/desktop"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
	"os"
	"strings"
)

// Run starts c against the daemon of this computer, in a window of the given size until the user has chosen another.
func Run(c desktop.Client, width, height core.Points) {
	if sshtunnel.AnswerSSH() {
		return
	}
	nsgo.Run(func(cx *core.Scope) {
		applog.Start()
		native.SetMainWindowFrame(cx, state.SavedWindowFrame(cx))
		nsgo.SetMainView(cx, func(cx *core.Scope) core.Node {
			return desktop.RootWithOptions(cx, c, state.BootOptions{AutoStartLocal: true, DaemonURL: os.Getenv("KAJI_DAEMON_URL")})
		})
	}, nsgo.WindowSize(width, height), nsgo.WindowConstraints(c.Limits))
}

// Surface is a layout that fills the window with content and has nothing to reveal.
func Surface(a *state.AppState, content core.Node) desktop.Surface {
	return desktop.Surface{Content: content, Overlay: core.Group{}, Visible: func() bool { return true }, Reveal: func() {}, BannerHeight: func() core.Points { return 0 }, OpenDesk: a.ActiveNav.Set}
}

func Client(title string, icon func() *core.SVG, home state.NavSection, page func(*core.Scope, *state.AppState) core.Node) desktop.Client {
	id := strings.ToLower(title)
	return desktop.Client{Client: state.Client{Name: id, OwnReleases: true}, Title: "Kaji " + title, Theme: theme.DesktopTheme, Limits: core.WindowConstraints{MinWidth: 840, MinHeight: 580},
		Layout: func(cx *core.Scope, a *state.AppState) desktop.Surface {
			motion.Flat.Provide(cx, func() bool { return true })
			colors := ui.ColorsOf(cx)
			a.ActiveNav.Set(home)
			atHome := func() bool {
				nav := a.ActiveNav.Get()
				return nav == home || nav == state.NavHome || nav == state.NavWorkspace && a.SelectedWorkspaceID.Get() == ""
			}
			back := func() { a.ActiveNav.Set(home) }
			bar := core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10, Padding: core.Symmetric(9, 18), Borders: core.Edges{Bottom: 1}}, StyleFunc: func() core.Style { return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}} }, Children: []core.Node{
				core.Show{When: func() bool { return !atHome() }, Then: func(cx *core.Scope) core.Node {
					return motion.IconButton{TestID: "focus-back", Icon: lucide.ArrowLeft, Size: 28, LabelFunc: func() string { return locales.BrowserBack(cx) }, OnPress: back}
				}},
				theme.Icon(icon, 20, colors.Accent), theme.Text(title, 17, ui.Semibold, colors.Text), core.View{Style: ui.FillRest},
				core.Show{When: func() bool { return a.ActiveNav.Get() != state.NavSettings }, Then: func(cx *core.Scope) core.Node {
					return motion.IconButton{TestID: "focus-settings", Icon: lucide.Settings, Size: 28, LabelFunc: func() string { return locales.NavSettings(cx) }, OnPress: func() { a.ActiveNav.Set(state.NavSettings) }}
				}},
			}}
			content := core.View{TestID: "client-" + id, Style: ui.FillRest, StyleFunc: theme.Filled(colors.Surface), Children: []core.Node{bar, core.Show{When: atHome, Then: func(cx *core.Scope) core.Node { return page(cx, a) }, Else: func(cx *core.Scope) core.Node { return desktop.Destination(cx, a) }}}}
			return Surface(a, content)
		}}
}
