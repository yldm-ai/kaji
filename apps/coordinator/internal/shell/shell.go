package shell

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/desktop"
	"github.com/yldm-ai/kaji/apps/internal/ui/desktop/workspace"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/screens"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
)

var Client = desktop.Client{
	Client: state.Client{Name: "coordinator", OwnReleases: true},
	Title:  "Kaji Coordinator",
	Theme:  theme.DesktopTheme,
	Limits: core.WindowConstraints{MinWidth: 860, MinHeight: 560},
	Layout: layout,
}

func RootWithOptions(cx *core.Scope, opts state.BootOptions) core.Node {
	return desktop.RootWithOptions(cx, Client, opts)
}

type desk struct {
	*state.AppState
	choosing, assigning, renaming *core.Signal[bool]
	query                         *core.Signal[string]
}

func (d *desk) mainID() string {
	if a := d.SelectedSession(); a != nil {
		if a.SideChatOf != "" {
			return a.SideChatOf
		}
		if a.ParentSessionID == "" && !a.Archived {
			return a.ID
		}
	}
	return ""
}

func (d *desk) side() bool {
	a := d.SelectedSession()
	return a != nil && a.SideChatOf != ""
}

func (d *desk) show(id string) {
	d.ActiveNav.Set(state.NavWorkspace)
	d.ActivePane.Set(state.PaneChat)
	if id != "" && id != d.SelectedSessionID.GetUntracked() {
		d.SelectSession(id)
	}
}

func (d *desk) follow(cx *core.Scope) {
	type place struct{ Host, Main string }
	last := core.NewPersisted(cx, "kaji.coordinator.main", place{}, core.PersistOptions{})
	restored := false
	root := core.NewMemo(cx, d.mainID)
	cx.Effect(func() {
		host := d.ActiveHostID.Get()
		main := root.Get()
		if !restored {
			saved := last.Get()
			if host == "" || len(d.Sessions.Get()) == 0 {
				return
			}
			restored = true
			if saved.Host == host && main == "" && d.SelectedWorkspaceID.Get() == "" {
				if a := d.Session(saved.Main); a != nil && !a.Archived && a.SideChatOf == "" && a.ParentSessionID == "" {
					cx.Untrack(func() { d.OpenSession(saved.Main) })
					return
				}
			}
		}
		if main != "" && host != "" {
			cx.Untrack(func() { last.Set(place{host, main}) })
		}
	})
	cx.Effect(func() {
		_ = root.Get()
		d.query.Set("")
	})
	// A side chat can arrive asynchronously from the dialog, /btw or a selection. Never steal focus from another project.
	cx.Effect(func() {
		id := d.SideChatID.Get()
		if id == "" {
			return
		}
		side := d.Session(id)
		if side == nil {
			return
		}
		here := side.SideChatOf != "" && side.SideChatOf == d.mainID() && side.WorkspaceID == d.SelectedWorkspaceID.Get()
		cx.Untrack(func() {
			if here {
				d.query.Set("")
				if opening := d.SideChatText(id); opening != "" {
					d.Chat.RestoreDraft(d.Chat.SessionDraftKey(id), opening, nil)
					d.SetSideChatText(id, "")
				}
				d.OpenSideChatInMain(id)
			} else {
				d.CloseSideChat()
			}
		})
	})
}

func layout(cx *core.Scope, app *state.AppState) desktop.Surface {
	motion.Flat.Provide(cx, func() bool { return true })
	d := &desk{AppState: app, choosing: core.NewSignal(cx, false), assigning: core.NewSignal(cx, false), renaming: core.NewSignal(cx, false), query: core.NewSignal(cx, "")}
	d.follow(cx)
	colors := ui.ColorsOf(cx)
	content := core.View{TestID: "coordinator", Style: core.Style{Direction: core.Row, FlexGrow: 1, MinHeight: core.Pt(0)}, StyleFunc: func() core.Style { return core.Style{Background: colors.Surface()} }, Children: []core.Node{
		d.sidebar(cx),
		core.View{Style: core.Style{Width: core.Pt(1)}, StyleFunc: func() core.Style { return core.Style{Background: colors.Line()} }},
		core.View{Style: ui.FillRest, Children: []core.Node{
			core.Show{When: d.settings, Then: func(cx *core.Scope) core.Node { return screens.SettingsScreen(cx, app, false) }, Else: func(cx *core.Scope) core.Node {
				return core.Show{When: func() bool { return app.SelectedWorkspace() != nil }, Then: func(cx *core.Scope) core.Node {
					return core.View{Style: ui.FillRest, Children: []core.Node{d.header(cx), workspace.ConversationColumn(cx, app, d.empty)}}
				}, Else: d.welcome}
			}},
		}},
		d.picker(cx), d.taskDialog(cx), d.renameDialog(cx),
	}}
	return desktop.Surface{Content: content, Overlay: core.Group{}, Visible: func() bool { return true }, Reveal: func() {}, BannerHeight: func() core.Points { return 0 }, OpenDesk: func(nav state.NavSection) { app.ActiveNav.Set(nav) }}
}

func (d *desk) settings() bool { return d.ActiveNav.Get() == state.NavSettings }
