package desktop

import (
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/base/dragdrop"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/nsgo-dev/nsgo/updater"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/system/appicon"
	"github.com/yldm-ai/kaji/apps/internal/ui/approot"
	deskworkspace "github.com/yldm-ai/kaji/apps/internal/ui/desktop/workspace"
	"github.com/yldm-ai/kaji/apps/internal/ui/modals"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/pet"
	"github.com/yldm-ai/kaji/apps/internal/ui/screens"
	"github.com/yldm-ai/kaji/apps/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/internal/ui/shortcuts"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
)

// RootWithOptions builds the adapted root of a client for both its executable and UI tests.
func RootWithOptions(cx *core.Scope, client Client, opts state.BootOptions) core.Node {
	// Touch screens get finger-sized controls and narrow windows get sheets for dialogs and menus; NSGo adapts neither unless the app asks.
	ui.SetAdapt(cx, ui.Adapt{Touch: ui.TouchAuto, Compact: ui.CompactAuto})
	opts.Client = client.Client
	return Root{Client: client, App: state.NewAppState(cx, opts)}
}

// Surface connects the product's content to the window's menus, notifications and overlays.
type Surface struct {
	BackgroundTasks  func() bool // Hide the quick panel after dispatch when the current page tracks the result.
	Content, Overlay core.Node
	Reveal           func()
	Visible          func() bool
	OpenDesk         func(state.NavSection)
	BannerHeight     func() core.Points
}

// Root owns the native window services that the desktop clients share.
type Root struct {
	Client Client
	App    *state.AppState
	// Secondary marks a window opened with New Window: it leaves the tray, the application menu, notifications and first-run sheets to the main window.
	Secondary bool
	// InitialWorkspaceID opens this workspace once the host lists it.
	InitialWorkspaceID string
}

func (r Root) Render(cx *core.Scope) core.Node {
	app := r.App
	colors := ui.ColorsOf(cx)

	if appicon.Supported && !r.Secondary {
		cx.Effect(func() {
			if !desktop.CanSetAppIcon(cx) {
				return
			}
			if err := desktop.SetAppIcon(cx, appicon.PNG(app.DockIcon.Get())); err != nil {
				app.NotifyError(err.Error())
			}
		})
	}
	if r.Client.Workbench {
		app.UseWorkbench()
	}
	approot.FollowPreferences(cx, app, r.Client.Theme)
	motion.Flat.Provide(cx, func() bool { return !r.Client.World })
	motion.Typed.Provide(cx, app.AppUpdate.Typed)

	surface := r.Client.Layout(cx, app)
	cx.Effect(func() {
		title := windowTitle(cx, app, r.Client.Title, surface.Visible)
		cx.Untrack(func() { desktop.SetTitle(cx, title) })
	})
	reveal := func() { app.Cloudflare.Leave(surface.Reveal) }
	app.Shell.RevealTool = func() {
		app.ActiveNav.Set(state.NavWorkspace)
		reveal()
	}
	window := desktop.CurrentWindow(cx)
	// showing is a menu item that shows a place, which a hidden window would not show and the Cloudflare page would cover.
	showing := func(show func()) func() {
		return func() {
			bringBack(window)
			app.Cloudflare.Leave(show)
		}
	}
	dispatchAction := func(id string) bool {
		ok := approot.RunAction(cx, app, id)
		if ok && (strings.HasPrefix(id, "nav.") || strings.HasPrefix(id, "pane.") || strings.HasPrefix(id, "workspace.jump.") || id == "settings.open" || id == "session.new" || id == "terminal.dock") {
			reveal()
		}
		return ok
	}

	// Keyboard shortcuts come from state.ShortcutActions and the user's overrides (see shortcuts.Bindings below).
	selectInitialWorkspace(cx, app, r.InitialWorkspaceID)
	if !r.Secondary {
		installNewWindow(cx, app, r.Client)
		rememberWindowFrame(cx, app)
		showFirstRunSheets(cx, app, surface.Visible, r.Client)
		installQuitGuard(cx, app, window)
	}

	// Only the primary window owns notifications and the badge, which is state's (AppState.initBadge). OS notifications come from the daemon's session_attention_required events, which pick one device (see state.handleSessionAttention).
	approot.OpenNotifications(cx, app, !r.Secondary, func() { bringBack(window) }, reveal)
	approot.WatchLinks(cx, app)
	if !r.Secondary {
		approot.OpenLinks(cx, app, func() { bringBack(window) })
	}

	if !r.Secondary {
		// Files and folders opened from the Finder, the Dock, `kaji open` or the command line.
		desktop.OnOpenFiles(cx, func(paths []string) {
			bringBack(window)
			app.Cloudflare.Leave(func() { app.OpenPaths(paths) })
		})

		// Background update checks while automatic checks are on, as often as updates.interval of the client's nsgo.yaml says.
		updater.CheckDaily(cx)
		app.AppUpdate.Watch(cx)
		app.WatchBackendReleases(cx)
		app.WatchHostDaemon(cx)
	}

	// Install native desktop application menu & system tray.
	if desktop.IsAvailable(cx) && !r.Secondary {
		// While another device controls this computer, a dot floats at the top of the screen over every app.
		if screens.RemoteControlDotAvailable(cx) {
			screens.RemoteControlDot(cx, app)
		}
		pet.Run(cx, app, reveal)
		screens.QuickTask(cx, app, surface.BackgroundTasks, func(cx *core.Scope, panel screens.QuickPanel) core.Node { return modals.QuickPrompt(cx, app, panel) }, func(show func()) { showing(show)() })
		screens.WindowPicture(cx, app)
		tray := desktop.NewTray(cx, desktop.TrayOptions{
			Tooltip: core.App().Name,
			Width:   28,
			View: func(tcx *core.Scope) core.Node {
				return core.View{
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Height: core.Pct(100)},
					Children: []core.Node{
						core.Icon{
							SVG: TrayIcon(),
							StyleFunc: func() core.Style {
								c := core.RGB(0x111111)
								if tcx.Dark() {
									c = core.RGB(0xffffff)
								}
								return core.Style{Width: core.Pt(15), Height: core.Pt(15), Color: c}
							},
						},
					},
				}
			},
			Menu: func() []desktop.MenuItem {
				var items []desktop.MenuItem
				// Being controlled from another device stays one click from ending, window or not.
				if len(app.RemoteDesktop.ControlledBy()) > 0 {
					items = append(items, desktop.MenuItem{Label: locales.TrayStopRemoteControl(cx), OnSelect: app.RemoteDesktop.StopAll}, desktop.MenuItem{Separator: true})
				}
				items = append(items, []desktop.MenuItem{
					{Label: locales.TrayShowWindow(cx, core.App().Name), OnSelect: window.Focus},
					{Label: locales.NewWorkspace(cx), OnSelect: showing(func() { approot.RunAction(cx, app, "workspace.new") })},
					{Label: locales.NavUsage(cx), OnSelect: showing(func() { app.UsageOpen.Set(true) })},
				}...)
				if app.Cloudflare != nil {
					items = append(items, desktop.MenuItem{Label: "Cloudflare", OnSelect: func() {
						bringBack(window)
						app.Cloudflare.Show()
					}})
				}
				return append(items, []desktop.MenuItem{
					{Label: locales.NavSettings(cx), OnSelect: showing(func() { app.ActiveNav.Set(state.NavSettings) })},
					{Label: locales.SettingsCheckUpdates(cx), OnSelect: func() { updater.Check(cx) }},
					{Separator: true},
					{Label: locales.TrayQuit(cx, core.App().Name), Role: desktop.MenuQuit},
				}...)
			},
		})
		keepWithoutWindow(cx, app, window, tray)
		followDock(cx, app, window)
		// The menu is rebuilt when a shortcut is rebound, so its key equivalents (which take the key before the window's bindings) follow the user's overrides.
		key := app.Shell.ShortcutCombo
		mac := cx.Env().OS() == core.OSMacOS
		// What an item acts on has to be on screen, else it is dimmed.
		inWorkspace := core.NewMemo(cx, func() bool {
			return app.ActiveNav.Get() == state.NavWorkspace && app.SelectedWorkspaceID.Get() != ""
		})
		stoppable := core.NewMemo(cx, func() bool { return inWorkspace.Get() && app.SelectedSessionRunning() })
		save, _ := state.ShortcutActionByID("file.save")
		saveable := core.NewMemo(cx, func() bool { return !save.NothingToActOn(app) })
		cx.Effect(func() {
			var panes []desktop.MenuItem
			for _, k := range shellkit.WorkspacePanes {
				if k == state.PaneTerminal {
					panes = append(panes, desktop.MenuItem{Separator: true})
				}
				_, label := shellkit.PaneMeta(cx, k)
				panes = append(panes, desktop.MenuItem{
					Label: label(), Shortcut: key("pane." + string(k)),
					OnSelect: showing(func() { app.OpenPane(k) }),
				})
			}
			// A Mac expects these in every app's menus, and only the menus give it their keys.
			var about, hide []desktop.MenuItem
			fullScreen := ""
			if mac {
				about = []desktop.MenuItem{{Label: locales.MenuAbout(cx, core.App().Name), Role: core.MenuAbout, OnSelect: showing(func() { app.OpenSetting("about.version") })}, {Separator: true}}
				hide = []desktop.MenuItem{
					{Label: locales.MenuServices(cx), Role: core.MenuServices},
					{Separator: true},
					{Label: locales.MenuHide(cx, core.App().Name), Role: core.MenuHide},
					{Label: locales.MenuHideOthers(cx), Role: core.MenuHideOthers},
					{Label: locales.MenuShowAll(cx), Role: core.MenuShowAll},
					{Separator: true},
				}
				fullScreen = "ctrl+meta+f"
			}
			menus := []desktop.MenuItem{
				{
					Label: core.App().Name,
					Items: slices.Concat(about, []desktop.MenuItem{
						{Label: locales.SettingsCheckUpdates(cx), OnSelect: func() { updater.Check(cx) }},
						{Label: locales.ShellWhatsNew(cx), OnSelect: func() {
							bringBack(window)
							app.Shell.ChangelogOpen.Set(true)
						}},
						{Label: locales.NavSettings(cx), Shortcut: key("settings.open"), OnSelect: showing(func() { app.ActiveNav.Set(state.NavSettings) })},
						{Separator: true},
					}, hide, []desktop.MenuItem{{Label: locales.TrayQuit(cx, core.App().Name), Role: core.MenuQuit, Shortcut: "mod+q"}}),
				},
				{
					Label: locales.MenuFile(cx),
					Items: []desktop.MenuItem{
						{Label: locales.NewWorkspace(cx), Shortcut: key("workspace.new"), OnSelect: showing(func() { approot.RunAction(cx, app, "workspace.new") })},
						{Label: locales.ShellNewWindow(cx), Shortcut: key("window.new"), OnSelect: func() { approot.RunAction(cx, app, "window.new") }},
						{Label: locales.ShellAddProject(cx), OnSelect: showing(func() { app.Shell.AddProjectTab.Set(state.AddProjectFolder); app.Shell.AddProjectOpen.Set(true) })},
						{Label: locales.WelcomeStartDemo(cx), OnSelect: showing(func() { app.CreateDemoWorkspace() })},
						{Separator: true},
						{Label: locales.EditorSave(cx), Shortcut: key("file.save"), Disabled: !saveable.Get(), OnSelect: func() { app.SaveOpenFile() }},
						{Separator: true},
						{Label: locales.MenuCloseWindow(cx), Role: core.MenuClose, Shortcut: "mod+w"},
					},
				},
				{
					Label: locales.MenuEdit(cx),
					Items: []desktop.MenuItem{
						// A focused field takes Undo first; elsewhere it takes back the last Done, Snooze or Archive.
						{Label: locales.ActionUndo(cx), Role: core.MenuUndo, Shortcut: "mod+z", OnSelect: func() { approot.RunAction(cx, app, "workspace.archive.undo") }},
						{Label: locales.MenuRedo(cx), Role: core.MenuRedo, Shortcut: "mod+shift+z"},
						{Separator: true},
						{Label: locales.MenuCut(cx), Role: core.MenuCut, Shortcut: "mod+x"},
						{Label: locales.ActionCopy(cx), Role: core.MenuCopy, Shortcut: "mod+c"},
						{Label: locales.MenuPaste(cx), Role: core.MenuPaste, Shortcut: "mod+v"},
						{Label: locales.ShellSelectAll(cx), Role: core.MenuSelectAll, Shortcut: "mod+a"},
					},
				},
				{
					Label: locales.MenuView(cx),
					Items: []desktop.MenuItem{
						{Label: locales.CommandCenter(cx), Shortcut: key("command-center.toggle"), OnSelect: func() {
							bringBack(window)
							approot.RunAction(cx, app, "command-center.toggle")
						}},
						{Label: locales.NavigationBack(cx), Shortcut: key("nav.back"), Disabled: !app.Shell.CanGoBack.Get(), OnSelect: showing(func() { app.Shell.Navigate(-1) })},
						{Label: locales.NavigationForward(cx), Shortcut: key("nav.forward"), Disabled: !app.Shell.CanGoForward.Get(), OnSelect: showing(func() { app.Shell.Navigate(1) })},
						{Label: locales.ShellGroupPanes(cx), Items: panes},
						{Label: locales.WorkspaceSplitMenu(cx), Disabled: !inWorkspace.Get(), Items: []desktop.MenuItem{
							{Label: locales.PaneSplitReview(cx), Shortcut: key("split.review"), Checkable: true, Checked: app.SplitPane.Get() == state.PaneDiff, OnSelect: showing(func() { app.ToggleReviewSplit() })},
							{Label: locales.SessionSplitToggle(cx), Shortcut: key("session.split.toggle"), Checkable: true, Checked: app.SplitPane.Get() == state.PaneSessionChat, OnSelect: showing(app.ToggleSessionSplit)},
							{Label: locales.PaneSplitClose(cx), Shortcut: key("split.close"), Disabled: !app.SplitOpen(), OnSelect: showing(func() { app.CloseSplit() })},
						}},
						{Label: locales.TerminalToolWindow(cx), Shortcut: key("terminal.dock"), Disabled: !app.DockAvailable(), Checkable: true, Checked: app.DockVisible(), OnSelect: showing(func() { app.Shell.ToggleTerminalDock() })},
						{Label: locales.SidebarToggle(cx), Shortcut: key("sidebar.toggle.left"), OnSelect: app.ToggleTasks},
						{Label: locales.ExplorerToggle(cx), Shortcut: key("sidebar.toggle.right"), Disabled: !inWorkspace.Get(), OnSelect: func() { app.ExplorerOpen.Update(func(v bool) bool { return !v }) }},
						{Label: locales.ShellFocusMode(cx), OnSelect: func() { app.Shell.ToggleFocusMode() }},
						{Label: locales.ShellCycleTheme(cx), OnSelect: func() { app.Shell.CycleTheme() }},
						{Separator: true},
						// Without their keys, which a macOS menu would take from a focused terminal, where they change the terminal's own size.
						{Label: locales.ShellTextLarger(cx), OnSelect: func() { app.StepTextSize(1) }},
						{Label: locales.ShellTextSmaller(cx), OnSelect: func() { app.StepTextSize(-1) }},
						{Label: locales.ShellTextDefault(cx), OnSelect: func() { app.ResetTextSize() }},
						{Separator: true},
						{Label: locales.MenuToggleFullScreen(cx), Shortcut: fullScreen, Disabled: !window.Visible(), OnSelect: func() { desktop.ToggleFullScreen(cx) }},
					},
				},
				{
					Label: locales.ShellSession(cx),
					Items: []desktop.MenuItem{
						{Label: locales.SessionNew(cx), Shortcut: key("session.new"), OnSelect: func() {
							bringBack(window)
							dispatchAction("session.new")
						}},
						{Label: locales.SessionStop(cx), Disabled: !stoppable.Get(), OnSelect: func() { app.StopActiveSession() }},
						{Separator: true},
						{Label: locales.HostPair(cx), OnSelect: func() {
							bringBack(window)
							app.PairDialogOpen.Set(true)
						}},
					},
				},
			}
			if mac {
				menus = append(menus, desktop.MenuItem{Label: locales.MenuWindow(cx), Role: core.MenuWindowMenu, Items: []desktop.MenuItem{
					{Label: locales.MenuMinimize(cx), Role: core.MenuMinimize},
					{Label: locales.MenuZoom(cx), Role: core.MenuZoom},
					{Separator: true},
					{Label: locales.MenuBringAllToFront(cx), Role: core.MenuBringAllToFront},
				}})
			}
			desktop.SetApplicationMenu(cx, append(menus, desktop.MenuItem{
				Label: locales.MenuHelp(cx),
				Role:  core.MenuHelpMenu,
				Items: []desktop.MenuItem{
					{Label: locales.ShortcutsModalTitle(cx), Shortcut: key("shortcuts.dialog.toggle"), OnSelect: showing(func() { app.ShortcutsDialogOpen.Set(true) })},
					{Label: locales.ReportProblem(cx), OnSelect: app.ReportProblem},
				},
			}))
		})
	}

	homeShown := core.NewMemo(cx, app.HomeShown)
	destinationMotion := motion.Swap(cx, func() {
		app.ActiveNav.Get()
		homeShown.Get()
	})

	return core.View{
		TestID: "kaji-root",
		Style:  core.Style{Transition: motion.Feedback, FlexGrow: 1, Direction: core.Row, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
		// Pointer and touch input anywhere in the window is user activity for notification routing at once (see state.RecordUserActivity).
		OnMouseMove:    func(core.MouseEvent) { app.RecordUserActivity() },
		OnTouchCapture: func(core.TouchEvent) { app.RecordUserActivity() },
		StyleFunc: func() core.Style {
			sa := cx.Env().SafeArea()
			bottom := sa.Bottom
			if kb := cx.Env().KeyboardHeight(); kb > bottom {
				bottom = kb
			}
			return core.Style{
				// Texts below take it unless they name a font of their own, as code does.
				FontFamily: app.InterfaceFamily(),
				Background: colors.Surface(),
				Padding: core.Edges{
					Top:    sa.Top,
					Right:  sa.Right,
					Bottom: bottom,
					Left:   sa.Left,
				},
			}
		},
		// One drag area for the window, so a sidebar row can be dropped on the composer to mention its session, or on the chat's right edge to open in the session split.
		Children: []core.Node{dragdrop.Area{Children: []core.Node{
			// Main screen content, under the notice that this computer is being controlled from another device.
			core.View{
				TestID: "destination-host",
				// Claim side buttons on press so native navigation cannot consume them before the click. Dialogs above this view keep their own input.
				OnMouseDown: func(core.MouseButtonEvent) { app.RecordUserActivity() },
				OnAuxClick: func(e core.AuxClickEvent) {
					switch e.Button {
					case core.MouseButtonBack:
						dispatchAction("nav.back")
					case core.MouseButtonForward:
						dispatchAction("nav.forward")
					}
				},
				Style: core.Style{Animated: destinationMotion, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), MinHeight: core.Pt(0)},
				StyleFunc: func() core.Style {
					if top := desktop.TitleBar(cx).Top; top > 0 && len(app.RemoteDesktop.ControlledBy()) > 0 {
						bar := core.RGB(0x102039)
						if app.Workbench() {
							bar = colors.Inset()
						}
						return core.Style{Padding: core.Edges{Top: top}, Background: bar}
					}
					return core.Style{}
				},
				Children: []core.Node{
					screens.RemoteControlNotice(cx, app), surface.Content,
					// Keep the scene under the native controls and reserve just their height for dragging. Kaji Desktop drags by its title bar, whose buttons this would cover.
					core.Show{When: func() bool { return !app.Workbench() }, Then: func(cx *core.Scope) core.Node {
						return core.View{TestID: "window-drag", Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOn}, StyleFunc: func() core.Style {
							return core.Style{Position: core.Absolute, Left: core.Pt(0), Right: core.Pt(0), Top: core.Pt(0), Height: core.Pt(desktop.TitleBar(cx).Top)}
						}}
					}},
				},
			},

			surface.Overlay,
			// Global modals, dialogs & Command Center
			modals.Root{App: app, RunAction: dispatchAction, OpenDesk: surface.OpenDesk},
			// A call goes on whatever the user looks at.
			deskworkspace.CallPanel(cx, app, func() core.Points {
				return desktop.TitleBar(cx).Top + surface.BannerHeight() + deskworkspace.BarsHeight(app)
			}),
			// Usage shows as a dialog over whatever destination shows.
			screens.UsageDialog(cx, app),
			// Remote desktop covers the app while it shows the active host's screen.
			screens.RemoteDesktopView(cx, app),
			// So does the Cloudflare console, with or without a host.
			screens.CloudflareView(cx, app),

			// Rebindable keyboard shortcuts
			shortcuts.Bindings(app, dispatchAction),

			deskworkspace.Toasts(app),
			cliActivity(cx),
		}}},
	}
}

// TrayIcon returns a clean SVG icon for the desktop menu bar / system tray.
func TrayIcon() *core.SVG {
	return theme.KajiMarkMonoSVG()
}

// windowTitle puts the name of the open workspace, bot or group before that of the client. A client that covers its console, as Kaji Studio does with the world, has only its own name then.
func windowTitle(cx *core.Scope, app *state.AppState, client string, visible func() bool) string {
	var name string
	switch nav := app.ActiveNav.Get(); {
	case visible != nil && !visible():
	case nav == state.NavWorkspace:
		if ws := app.SelectedWorkspace(); ws != nil {
			name = ws.Title
		}
	case nav == state.NavBotHub:
		if bot := app.Bots.SelectedBot(); bot != nil {
			name = bot.Name
		} else if grp := app.Bots.SelectedGroup(); grp != nil {
			name = grp.Name
		} else {
			name = locales.BotsSectionTitle(cx)
		}
	}
	if name == "" {
		return client
	}
	return name + " — " + client
}
