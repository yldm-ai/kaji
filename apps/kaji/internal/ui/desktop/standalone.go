package desktop

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// StudioURL only activates the independent application. It carries no workspace or credentials.
const StudioURL = "kaji-studio://open"

func standalone(cx *core.Scope, app *state.AppState) Surface {
	// A previous release could leave this computer in the office.
	if app.ActiveNav.GetUntracked() == state.NavStudio {
		app.ActiveNav.Set(state.NavHome)
	}
	app.Shell.LaunchStudio = func() {
		cx.OpenURL(StudioURL, func(opened bool) {
			if !opened {
				app.NotifyError(locales.StudioLaunchFailed(cx))
			}
		})
	}
	visible := func() bool { return true }
	zero := func() core.Points { return 0 }
	return Surface{
		Content: core.View{TestID: "ade-console", Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)}, StyleFunc: func() core.Style { return core.Style{Margin: core.Edges{Top: desktop.TitleBar(cx).Top}} }, Children: []core.Node{Console(cx, app, visible, nil, zero)}},
		Overlay: core.Group{}, Visible: visible, BannerHeight: zero, Reveal: func() {},
		OpenDesk: func(nav state.NavSection) {
			if nav == state.NavStudio {
				app.OpenStudio()
				return
			}
			if nav == state.NavWorkspace && app.SelectedWorkspaceID.GetUntracked() == "" {
				for _, w := range app.Workspaces.GetUntracked() {
					if !w.Archived {
						app.SelectWorkspace(w.ID)
						return
					}
				}
				app.NewWorkspaceOpen.Set(true)
				return
			}
			app.ActiveNav.Set(nav)
		},
	}
}
