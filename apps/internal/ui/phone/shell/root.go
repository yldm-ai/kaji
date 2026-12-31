package shell

import (
	"github.com/nsgo-dev/nsgo/base/dragdrop"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/changelog"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/approot"
	"github.com/yldm-ai/kaji/apps/internal/ui/modals"
	formdata "github.com/yldm-ai/kaji/apps/internal/ui/modals/forms"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone/navigation"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone/pages"
	reviewui "github.com/yldm-ai/kaji/apps/internal/ui/phone/review"
	sheetui "github.com/yldm-ai/kaji/apps/internal/ui/phone/sheets"
	"github.com/yldm-ai/kaji/apps/internal/ui/pictures"
	"github.com/yldm-ai/kaji/apps/internal/ui/screens"
	"github.com/yldm-ai/kaji/apps/internal/ui/shortcuts"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/internal/ui/workspace"
)

// RootWithOptions builds the root of client, for its executable and for UI tests.
func RootWithOptions(cx *core.Scope, client Client, opts state.BootOptions) core.Node {
	ui.SetAdapt(cx, ui.Adapt{Touch: ui.TouchAuto, Compact: ui.CompactAuto})
	starts := state.NewStartGuard(cx)
	begin := func(cx *core.Scope) core.Node {
		starts.Begin(cx, opts.SafeStart)
		return Root{Client: client, App: state.NewAppState(cx, opts)}
	}
	if !starts.Broken() {
		return begin(cx)
	}
	chosen := core.NewSignal(cx, false)
	return core.Show{When: chosen.Get, Then: begin, Else: func(cx *core.Scope) core.Node {
		return safeStart(cx, func(safe bool) {
			opts.SafeStart = safe
			chosen.Set(true)
		})
	}}
}

// Root is an app for phones, also on a tablet: its shell over the active host, the pairing page without one, and what opens over any page.
type Root struct {
	Client Client
	App    *state.AppState
}

func (r Root) Render(cx *core.Scope) core.Node {
	app, colors := r.App, ui.ColorsOf(cx)
	stack := navigation.Mount(app, r.Client.tabs()...)
	pages.UseDestinations(cx)
	workspace.FindBar.Provide(cx, func(f workspace.FindControls) core.Node {
		return phone.Find{ID: f.ID, Value: f.Value, OnChange: f.OnChange, Placeholder: f.Placeholder, At: f.At, None: f.None, Prev: f.Prev, Next: f.Next, Close: f.Close}
	})
	pictures.TouchButton.Provide(cx, func(b motion.IconButton) core.Node {
		return phone.IconButton{TestID: b.TestID, Icon: b.Icon, Label: b.LabelFunc, Disabled: b.Disabled, OnPress: b.OnPress}
	})
	// These two are panels on the desktop. Here SidebarOpen is the Spaces tab, and the explorer is a page.
	app.SidebarOpen.Set(false)
	app.ExplorerOpen.Set(false)
	app.DiffUnified.Set(true)
	// Start with the first tab unless WatchReturn restores an interrupted conversation.
	stack.SelectMobileTab(r.Client.Tabs[0].ID)
	motion.Flat.Provide(cx, func() bool { return true })
	phone.ProvideOverlays(cx)
	approot.FollowPreferences(cx, app, r.Client.Theme)

	welcome(cx, app)
	// Every page the app opens is pushed over the one that shows, so there is nothing to bring to the front.
	// What these open is in the app itself, not in the page of the computer over it.
	approot.OpenNotifications(cx, app, true, app.ComputerUI.StepAside, func() {})
	approot.WatchLinks(cx, app)
	approot.OpenLinks(cx, app, app.ComputerUI.StepAside)
	stack.WatchReturn(cx)

	run := func(id string) bool {
		// Beside a page the tabs are what the desktop's sidebar is. In one column the key goes to the Spaces tab.
		if id == "sidebar.toggle.left" && stack.PhoneColumns.GetUntracked() {
			return stack.ToggleList()
		}
		return approot.RunAction(cx, app, id)
	}
	phone.ProvideSheets(cx)
	cx.Post(app.ComputerUI.Mounted)
	// A tablet keeps the dialogs, for which it has the room.
	var sheets *formdata.Sheets
	if core.Untracked(cx, cx.Env().Idiom) != core.IdiomTablet {
		sheets = sheetui.New()
		workspace.RuleView.Provide(cx, reviewui.RuleSheet)
		workspace.SkillView.Provide(cx, reviewui.SkillSheet)
	}
	return core.View{
		TestID: "kaji-root",
		Style:  core.Style{FlexGrow: 1, Direction: core.Row, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
		// Input anywhere is user activity for notification routing at once (see state.RecordUserActivity).
		OnMouseMove:    func(core.MouseEvent) { app.RecordUserActivity() },
		OnTouchCapture: func(core.TouchEvent) { app.RecordUserActivity() },
		// The app draws under the status bar and the home indicator: its pages keep clear of them and of the keyboard.
		StyleFunc: theme.Filled(colors.Background),
		Children: []core.Node{dragdrop.Area{Children: []core.Node{
			core.View{TestID: "destination-host", Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), MinHeight: core.Pt(0)}, Children: []core.Node{
				Shell(cx, r.Client, app),
			}},
			modals.Root{App: app, RunAction: run, OpenDesk: func(nav state.NavSection) { openDesk(app, nav) }, Sheets: sheets},
			// Remote desktop covers the app while it shows the active host's screen, and so does the Cloudflare console, with or without a host.
			screens.RemoteDesktopView(cx, app),
			screens.CloudflareView(cx, app),
			shortcuts.Bindings(app, run),
			computerPage(app),
			phone.Toasts(app),
		}}},
	}
}

// welcome has a phone join a computer that is set up already: it starts in the system's language in the control room, and the wizard stays on the computer, whose company can still be set up from Settings. A phone that was updated shows what is new once it is connected.
func welcome(cx *core.Scope, app *state.AppState) {
	if app.SkipFirstRun() {
		return
	}
	done := false
	cx.Effect(func() {
		if done || app.ConnStatus.Get() != "connected" {
			return
		}
		done = true
		cx.Untrack(func() {
			sh := app.Shell
			if !sh.OnboardingCompleted.Get() {
				sh.CompleteOnboarding(changelog.Latest())
			}
			// The change of the default keys is news for a tablet with a keyboard. A phone's sheet has no keys to compare.
			env := cx.Env()
			sh.OpenWhatsNew(changelog.NewerThan(changelog.Latest(), sh.LastSeenRelease.Get()), env.Idiom() == core.IdiomTablet && env.HardwareKeyboard())
		})
	})
}

// openDesk shows the page that stands for the desktop's nav.
func openDesk(app *state.AppState, nav state.NavSection) {
	switch nav {
	case state.NavWorkspace:
		app.ActiveNav.Set(state.NavWorkspace)
	default:
		navigation.Of(app.Shell).SelectMobileTab(navigation.MobileTabControl)
	}
}
