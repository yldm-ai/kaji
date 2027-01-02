//go:build !js

// Package workbench holds the UI tests of Kaji Desktop.
package workbench

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/desktop"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// start opens Kaji Desktop on a daemon of its own.
func start(t *testing.T, w, h core.Points, extra ...nsgotest.Option) (*nsgotest.App, *server.Daemon, *state.AppState) {
	t.Helper()
	fixture.QuietShell(t)
	d := fixture.StartTestDaemon(t)
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
		return desktop.Root{Client: desktop.ADE, App: st}
	}, append([]nsgotest.Option{nsgotest.Size(w, h), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}), fixture.EnglishStorage(nil)}, extra...)...)
	app.WaitFor("id:ade-console", 5*time.Second)
	return app, d, st
}

// openDemo opens the demo workspace with a change in its files, and returns its folder.
func openDemo(t *testing.T, app *nsgotest.App, d *server.Daemon) string {
	t.Helper()
	app.WaitFor("id:welcome-start-demo", 5*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("id:workspace-surface >> text:Analysis for", 10*time.Second)
	cwd := fixture.DemoWorkspaceCwd(t, d)
	if err := os.WriteFile(filepath.Join(cwd, "main.go"), []byte("package main\n\nimport \"fmt\"\n\nfunc main() {\n\tfmt.Println(\"Kaji Desktop\")\n}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	app.WaitFor("id:explorer-file-main.go", 5*time.Second)
	return cwd
}

// chatInTheMiddle fails the test unless the conversation is the main pane and lies between the sidebar and beside, the TestID of what is open at its right.
func chatInTheMiddle(t *testing.T, app *nsgotest.App, st *state.AppState, beside string) {
	t.Helper()
	if pane := fixture.ReadState(app, st.ActivePane.GetUntracked); pane != state.PaneChat {
		t.Fatalf("%s took the conversation's place", pane)
	}
	list, chat, tool := app.Find("id:left-sidebar").WindowFrame(), app.Find("id:primary-pane-host").WindowFrame(), app.Find("id:"+beside).WindowFrame()
	if chat.Origin.X < list.Origin.X+list.Size.Width || chat.Size.Width < 220 || tool.Origin.X < chat.Origin.X+chat.Size.Width {
		t.Fatalf("the conversation is not between the two: sidebar %+v, conversation %+v, %s %+v", list, chat, beside, tool)
	}
}

// Workbench walks the window as a user of an editor does: the projects at the left, a conversation, a file and a diff beside it, a terminal below, and closes each again.
func Workbench(t *testing.T) {
	app, d, st := start(t, 1440, 900)
	app.WaitFor("id:welcome-import-session", 10*time.Second)
	app.Settle()
	app.Screenshot("workbench/01-empty")
	app.Find("id:workbench-navigation >> id:nav-projects")
	if app.Exists("id:sidebar-empty-new") || app.Exists("id:sidebar-empty-demo") {
		t.Fatal("the sidebar repeats the start actions")
	}
	openDemo(t, app, d)
	app.Settle()
	chatInTheMiddle(t, app, st, "desktop-explorer-panel")
	app.Screenshot("workbench/02-conversation")
	const grip = "id:composer-resize"
	inputHeight := func() core.Points { return app.Find("id:session-composer-input").WindowFrame().Size.Height }
	original := inputHeight()
	app.Pan(grip, core.Point{Y: -32}, core.Point{Y: -96})
	app.Settle()
	if h := inputHeight(); h != original+96 {
		t.Fatalf("drag raised the input from %v to %v, want %v", original, h, original+96)
	}
	app.Screenshot("workbench/14-composer-height")
	app.DoublePress(grip)
	app.Settle()
	if h := inputHeight(); h != original {
		t.Fatalf("double press left the input at %v, want %v", h, original)
	}
	app.Find("id:workbench-titlebar >> id:ws-header")
	if app.Exists("id:workspace-surface >> id:ws-header") {
		t.Fatal("workspace actions take a second toolbar")
	}
	rail := app.Find("id:workbench-navigation").WindowFrame()
	list := app.Find("id:sidebar-scroll").WindowFrame()
	if rail.Origin.X+rail.Size.Width > list.Origin.X+1 || rail.Size.Height < list.Size.Height {
		t.Fatalf("navigation %+v does not sit beside the list %+v", rail, list)
	}
	if app.Exists("id:right-tool-stripe") {
		t.Fatal("the explorer already has its own file and port controls")
	}
	app.Find("id:desktop-tool-rail >> id:rail-browser")
	if app.Exists("id:ws-new-tab") || app.Exists("id:sidebar-compose") {
		t.Fatal("the toolbar or sidebar repeats the tool rail or new conversation action")
	}
	app.Press("id:sidebar-options")
	app.WaitFor("id:sidebar-show-filter", 3*time.Second)
	for _, id := range []string{"sidebar-group-project", "sidebar-group-status", "sidebar-group-timeline", "sidebar-group-topic", "sidebar-fold-projects"} {
		app.WaitFor("id:"+id, 3*time.Second)
	}
	if app.Exists("id:workbench-group-project") || app.Exists("id:sidebar-quick-fold") {
		t.Fatal("the list repeats its menu controls")
	}
	app.Key("escape")
	app.WaitForGone("id:sidebar-show-filter", 3*time.Second)
	const edge = "id:workbench-resize"
	app.Pan(edge, core.Point{X: 18}, core.Point{X: 46})
	app.Settle()
	if got := app.Find("id:sidebar-scroll").WindowFrame().Size.Width; got <= list.Size.Width {
		t.Fatalf("sidebar stayed at %v after dragging from %v", got, list.Size.Width)
	}
	app.Press("id:workbench-focus")
	app.WaitForGone("id:sidebar-scroll", 3*time.Second)
	app.Press("id:workbench-focus")
	app.WaitFor(edge, 3*time.Second)
	app.Settle()
	if got := app.Find("id:sidebar-scroll").WindowFrame().Size.Width; got <= list.Size.Width {
		t.Fatal("focus lost the sidebar width")
	}
	app.DoublePress(edge)
	app.Settle()
	if got := app.Find("id:sidebar-scroll").WindowFrame().Size.Width; got != list.Size.Width {
		t.Fatalf("reset sidebar width %v, want %v", got, list.Size.Width)
	}
	if app.Exists("id:composer-workspace") || app.Exists("id:composer-branch") {
		t.Fatal("the composer duplicates workspace navigation")
	}
	session := fixture.ReadState(app, st.SelectedSessionID.GetUntracked)
	app.Press("id:workbench-new-chat")
	app.WaitFor("id:session-start-mark", 5*time.Second)
	app.Press("id:ws-row-" + fixture.ReadState(app, st.SelectedWorkspaceID.GetUntracked))
	fixture.WaitState(t, app, 5*time.Second, func() bool { return st.SelectedSessionID.GetUntracked() == session })
	app.WaitForGone("id:session-start-mark", 5*time.Second)
	app.Press("id:right-explorer >> id:explorer-tab-ports")
	app.WaitFor("id:explorer-ports-panel", 5*time.Second)
	app.Press("id:right-explorer >> id:explorer-tab-files")
	app.WaitFor("id:explorer-file-main.go", 5*time.Second)
	if g := fixture.ReadState(app, st.Shell.GroupingNow); g != state.SidebarGroupProject {
		t.Fatalf("the sidebar groups by %q", g)
	}

	workspace := "id:ws-row-" + fixture.ReadState(app, st.SelectedWorkspaceID.GetUntracked)
	app.WaitFor(workspace, 3*time.Second)
	app.Type("id:sidebar-filter", "unmatched-workspace-7641")
	app.WaitForGone(workspace, 3*time.Second)
	app.WaitFor("id:sidebar-no-results", 3*time.Second)
	app.Key("escape")
	app.WaitFor(workspace, 3*time.Second)
	app.Type("id:sidebar-filter", "unmatched-workspace-7641")
	app.Press("id:sidebar-filter-clear")
	app.WaitFor(workspace, 3*time.Second)
	for _, group := range []string{state.SidebarGroupStatus, state.SidebarGroupTimeline, state.SidebarGroupProject} {
		fixture.SidebarOption(app, "sidebar-group-"+group)
		fixture.WaitState(t, app, 3*time.Second, func() bool { return st.Shell.GroupingNow() == group })
	}
	app.WaitFor(workspace, 3*time.Second)

	// The panel of a voice call leaves the bars at the top free.
	app.Post(func() { st.Call.SessionID.Set(st.SelectedSessionID.GetUntracked()) })
	app.WaitFor("id:call-panel", 3*time.Second)
	app.Settle()
	app.Screenshot("workbench/11-call")
	if panel, chat := app.Find("id:call-panel").WindowFrame(), app.Find("id:primary-pane-host").WindowFrame(); panel.Origin.Y < chat.Origin.Y {
		t.Fatalf("the call at %+v covers the bars over the conversation at %+v", panel, chat)
	}
	app.Post(func() { st.Call.SessionID.Set("") })
	app.WaitForGone("id:call-panel", 3*time.Second)

	// A file opens beside the conversation, with a tab of its own.
	app.Press("id:explorer-file-main.go")
	app.WaitFor("id:workbench-tools >> id:tab-editor", 5*time.Second)
	app.Settle()
	chatInTheMiddle(t, app, st, "workbench-tools")
	app.Screenshot("workbench/03-editor")
	dividerGoesBack(t, app, "workspace-columns-handle-0", "split-pane-host", core.Point{X: -60})
	if share := fixture.ReadState(app, st.SplitRatio.GetUntracked); share != 0 {
		t.Fatalf("after a double click on its divider the split keeps %v of the row, want the even split", share)
	}

	// So does the review, in the same place, and the tabs go between them.
	app.Press("id:workbench-review")
	app.WaitFor("id:workbench-tools >> id:tab-diff", 5*time.Second)
	app.WaitFor("id:pane-diff", 5*time.Second)
	app.Settle()
	chatInTheMiddle(t, app, st, "workbench-tools")
	app.Screenshot("workbench/04-diff")
	app.Press("id:workbench-tools >> id:tab-editor")
	fixture.WaitState(t, app, 3*time.Second, func() bool { return st.SplitPane.GetUntracked() == state.PaneEditor })

	// The terminal lies under both, from the title bar and from the tool's key.
	app.Press("id:workbench-terminal")
	app.WaitFor("id:terminal-dock", 5*time.Second)
	app.Settle()
	chatInTheMiddle(t, app, st, "workbench-tools")
	chat, dock := app.Find("id:primary-pane-host").WindowFrame(), app.Find("id:terminal-dock").WindowFrame()
	if dock.Origin.Y < chat.Origin.Y+chat.Size.Height {
		t.Fatalf("the terminal at %+v is not under the conversation at %+v", dock, chat)
	}
	fixture.WaitState(t, app, 10*time.Second, func() bool { return st.ActiveTerminalID.GetUntracked() != "" })
	app.Settle()
	app.Screenshot("workbench/05-terminal")
	dividerGoesBack(t, app, "workspace-rows-handle-0", "terminal-dock", core.Point{Y: -60})
	app.Post(func() { st.Shell.TogglePane(state.PaneTerminal) })
	fixture.WaitState(t, app, 3*time.Second, func() bool { return !st.DockVisible() })
	app.Post(func() { st.OpenPane(state.PaneTerminal) })
	fixture.WaitState(t, app, 3*time.Second, st.DockVisible)
	app.Press("id:workbench-terminal")
	fixture.WaitState(t, app, 3*time.Second, func() bool { return !st.DockVisible() })

	// Closing the tools leaves the conversation, and so does its tab's button.
	app.Press("id:workbench-tools-close")
	app.WaitForGone("id:workbench-tools", 3*time.Second)
	app.Press("id:workbench-review")
	app.WaitFor("id:workbench-tools >> id:tab-close-diff", 3*time.Second)
	app.Press("id:tab-close-diff")
	app.WaitForGone("id:workbench-tools", 3*time.Second)

	// Both side panels go away and come back.
	app.Press("id:btn-toggle-sidebar")
	app.WaitForGone("id:left-sidebar", 3*time.Second)
	app.Find("id:workbench-navigation >> id:nav-projects")
	app.Settle()
	app.Screenshot("workbench/13-compact-navigation")
	app.Press("id:workbench-files")
	fixture.WaitState(t, app, 3*time.Second, func() bool { return !st.ExplorerOpen.GetUntracked() })
	app.Press("id:btn-toggle-sidebar")
	app.WaitFor("id:left-sidebar", 3*time.Second)

	app.Press("id:workbench-command")
	fixture.WaitState(t, app, 3*time.Second, st.CommandOpen.GetUntracked)
	app.Settle()
	app.Screenshot("workbench/06-commands")
	app.Key("escape")
	app.Press("id:nav-settings")
	app.WaitForGone("id:left-sidebar", 3*time.Second)
	app.Settle()
	if app.Exists("id:btn-toggle-sidebar") {
		t.Fatal("settings still offers to toggle the hidden workspace list")
	}
	list, page := app.Find("id:settings-column").WindowFrame(), app.Find("id:settings-detail-host").WindowFrame()
	if page.Origin.X < list.Origin.X+list.Size.Width || app.Exists("id:settings-constellation") {
		t.Fatalf("the settings %+v are not beside their list %+v", page, list)
	}
	app.Screenshot("workbench/07-settings")
	app.Press("id:settings-nav-" + state.SettingsAppearance)
	app.WaitFor("id:settings-page-"+state.SettingsAppearance, 3*time.Second)
	app.Press("id:btn-settings-back")
	app.WaitFor("id:left-sidebar", 3*time.Second)
	app.Press("id:nav-home")
	app.WaitFor("id:home-surface", 3*time.Second)
	app.Settle()
	app.Screenshot("workbench/09-home")
}

// dividerGoesBack drags a divider and checks that a double click gives the panel beside it the size it had before.
func dividerGoesBack(t *testing.T, app *nsgotest.App, handle, panel string, by core.Point) {
	t.Helper()
	size := func() core.Size { return app.Find("id:" + panel).WindowFrame().Size }
	before := size()
	app.Pan("id:"+handle, by)
	app.Settle()
	if size() == before {
		t.Fatalf("dragging %s leaves %s at %+v", handle, panel, before)
	}
	app.DoublePress("id:" + handle)
	app.Settle()
	if after := size(); after != before {
		t.Fatalf("a double click on %s gives %s %+v, want %+v", handle, panel, after, before)
	}
}

// SplitComposer checks that each side owns its draft and height, including when the terminal takes some of the available room.
func SplitComposer(t *testing.T) {
	app, d, st := start(t, 1440, 900)
	cwd := openDemo(t, app, d)
	ws := fixture.ReadState(app, st.SelectedWorkspaceID.GetUntracked)
	main := fixture.ReadState(app, st.SelectedSessionID.GetUntracked)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	other, err := fixture.DialTestDaemon(t, d).CreateSession(ctx, protocol.CreateSessionRequest{WorkspaceID: ws, Cwd: cwd, Config: protocol.SessionConfig{Provider: "demo", Title: "Review"}})
	if err != nil {
		t.Fatal(err)
	}
	app.WaitFor("id:session-tab-"+other.ID, 5*time.Second)
	app.Press("id:session-tab-" + main)
	app.Post(func() { st.OpenSessionSplit(other.ID) })
	const grip, input = "id:session-split-resize", "id:session-split-composer-input"
	app.WaitFor(grip, 5*time.Second)
	app.Type(input, "Review draft")
	app.Settle()
	height := func(id string) core.Points { return app.Find(id).WindowFrame().Size.Height }
	left, right := height("id:session-composer-input"), height(input)
	app.Pan(grip, core.Point{Y: -40}, core.Point{Y: -100})
	app.Settle()
	if height(input) != right+100 || height("id:session-composer-input") != left {
		t.Fatal("dragging the split grip must resize only the split editor")
	}
	app.Press("id:workbench-terminal")
	app.WaitFor("id:terminal-dock", 5*time.Second)
	app.Settle()
	app.Pan(grip, core.Point{Y: -50}, core.Point{Y: -450})
	app.Settle()
	field, dock := app.Find(input).WindowFrame(), app.Find("id:terminal-dock").WindowFrame()
	if field.Origin.Y+field.Size.Height > dock.Origin.Y || height("id:session-split-conversation") < 1 {
		t.Fatalf("split input %+v squeezed the conversation or overlaps terminal %+v", field, dock)
	}
	app.DoublePress(grip)
	app.Settle()
	if height(input) != right || app.Find(input).Text != "Review draft" {
		t.Fatal("resetting the split editor must restore automatic height and keep its draft")
	}
}

// HasNoWorld opens every section: none shows a piece of Studio's world, and the office is not one of them.
func HasNoWorld(t *testing.T) {
	app, _, st := start(t, 1280, 820)
	toggleTools := func() {
		for _, tool := range []string{string(state.NavProjects), string(state.NavFleet), string(state.NavAutomations), string(state.NavStudio), state.ToolImportSession} {
			st.Shell.ToggleTool(tool)
		}
	}
	app.Post(toggleTools)
	app.Settle()
	for _, id := range []string{"nav-projects", "nav-fleet", "nav-automations", "nav-studio", "welcome-import-session"} {
		if app.Exists("id:" + id) {
			t.Errorf("hidden tool %s is visible", id)
		}
	}
	app.Post(toggleTools)
	app.WaitFor("id:welcome-import-session", 3*time.Second)
	if offered := fixture.ReadState(app, st.OffersStudio); app.Exists("id:nav-studio") != offered {
		t.Errorf("Kaji Studio shows in the sidebar: %t, want %t on this system", !offered, offered)
	}
	world := []string{"id:campus-journal", "id:campus-desk", "id:campus-ribbon", "id:campus-explore", "id:atelier-belt", "id:journal-guide-art", "id:sky-compass", "id:studio-surface", "id:observatory-telescope", "id:relay-chart", "id:settings-constellation"}
	for _, nav := range []state.NavSection{state.NavHome, state.NavPulls, state.NavTasks, state.NavProjects, state.NavFleet, state.NavBotHub, state.NavAutomations, state.NavSettings, state.NavStudio} {
		switch nav {
		case state.NavProjects, state.NavFleet, state.NavAutomations:
			app.Press("id:workbench-navigation >> id:nav-" + string(nav))
			fixture.WaitState(t, app, 3*time.Second, func() bool { return st.ActiveNav.GetUntracked() == nav })
		default:
			app.Post(func() { st.ActiveNav.Set(nav) })
		}
		app.Settle()
		if nav != state.NavStudio && nav != state.NavHome {
			app.Screenshot("workbench/page-" + string(nav))
		}
		for _, id := range world {
			if app.Exists(id) {
				t.Errorf("%s shows %s", nav, id)
			}
		}
	}
	app.Post(func() { st.ActiveNav.Set(state.NavHome); st.UsageOpen.Set(true) })
	app.WaitFor("id:screen-usage", 3*time.Second)
	app.Settle()
	if app.Exists("text:Resource ledger") {
		t.Error("the usage is a ledger of the world")
	}
	app.Post(func() { st.UsageOpen.Set(false); st.Shell.StartOnboarding(state.OnboardingFirstRunSteps(false)) })
	app.WaitFor("id:onboarding-route", 3*time.Second)
	app.Settle()
	if !app.Exists("id:onboarding-dialog") || app.Exists("text:/Skyport/") {
		t.Error("the first run is a map of the world")
	}
	if nav := fixture.ReadState(app, st.ActiveNav.GetUntracked); nav == state.NavStudio {
		t.Error("the window is in the studio's office")
	}
}

// LeavesTerminal types in the terminal of the dock, which stays on screen, and opens something else: the keyboard goes there, so the app's keys work again.
func LeavesTerminal(t *testing.T) {
	app, d, st := start(t, 1440, 900, nsgotest.Environment(core.Environment{OS: core.OSLinux, Idiom: core.IdiomDesktop}))
	openDemo(t, app, d)
	app.Press("id:workbench-terminal")
	app.WaitFor("id:terminal-dock", 5*time.Second)
	fixture.WaitState(t, app, 10*time.Second, func() bool { return st.ActiveTerminalID.GetUntracked() != "" })
	inTerminal := func() {
		t.Helper()
		app.Press("id:terminal-active-screen")
		fixture.WaitState(t, app, 3*time.Second, func() bool { return st.FocusedTerminalID.GetUntracked() == st.ActiveTerminalID.GetUntracked() })
	}
	left := func(what string) {
		t.Helper()
		app.WaitUntil(3*time.Second, func() bool {
			return fixture.ReadState(app, func() bool { return st.FocusedTerminalID.GetUntracked() == "" })
		})
		if !fixture.ReadState(app, st.DockVisible) {
			t.Fatalf("%s closed the dock", what)
		}
		app.Key("mod+k")
		app.WaitFor("id:command-center-palette", 3*time.Second)
		app.Key("escape")
		app.WaitForGone("id:command-center-palette", 3*time.Second)
	}

	inTerminal()
	// Exercise the focused terminal all the way to the shell. The echoed command is not the result.
	cl := fixture.DialTestDaemon(t, d)
	id := fixture.ReadState(app, st.ActiveTerminalID.GetUntracked)
	for _, key := range "echo terminalinput0044" {
		if key == ' ' {
			app.Key("space")
		} else {
			app.Key(string(key))
		}
	}
	app.Key("enter")
	app.WaitUntil(10*time.Second, func() bool {
		out, err := cl.CaptureTerminal(t.Context(), id)
		return err == nil && slices.Contains(strings.Split(out, "\n"), "terminalinput0044")
	})
	app.Press("id:explorer-file-main.go")
	app.WaitFor("id:workbench-tools >> id:tab-editor", 5*time.Second)
	left("a file")

	inTerminal()
	app.Press("id:workbench-review")
	app.WaitFor("id:workbench-tools >> id:tab-diff", 5*time.Second)
	left("the review")

	inTerminal()
	app.Press("id:workbench-tools >> id:tab-editor")
	left("a document's tab")

	inTerminal()
	session := fixture.ReadState(app, st.SelectedSessionID.GetUntracked)
	app.Press("id:session-tab-" + session)
	app.WaitUntil(3*time.Second, func() bool { return app.Find("id:session-composer-input").Focused })
	left("a session's tab")
}

// ReviewKeepsItsKeys types while nothing has the keyboard: beside the review, whose letters are keys, nothing goes to the message, and without it the text is the message again.
func ReviewKeepsItsKeys(t *testing.T) {
	app, d, _ := start(t, 1440, 900)
	openDemo(t, app, d)
	const composer = "id:session-composer-input"
	app.Press("id:workbench-review")
	app.WaitFor("id:workbench-tools >> id:tab-diff", 5*time.Second)
	app.WaitFor("id:pane-diff", 5*time.Second)
	app.Key("x")
	app.Settle()
	if v := app.Find(composer); v.Text != "" || v.Focused {
		t.Fatalf("typing beside the review made the message %q, focused %v", v.Text, v.Focused)
	}
	app.Press("id:workbench-review")
	app.WaitForGone("id:pane-diff", 5*time.Second)
	app.Key("h")
	app.Key("i")
	app.WaitUntil(3*time.Second, func() bool { v := app.Find(composer); return v.Text == "hi" && v.Focused })
}

// TerminalsStay goes back and forth between two workspaces whose terminals show below: each shows its own at once.
func TerminalsStay(t *testing.T) {
	app, d, st := start(t, 1440, 900)
	openDemo(t, app, d)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	res, err := fixture.DialTestDaemon(t, d).CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), Title: "Second"})
	if err != nil {
		t.Fatal(err)
	}
	workspaces := []string{fixture.ReadState(app, st.SelectedWorkspaceID.GetUntracked), res.Workspace.ID}
	terminals := map[string]string{}
	for _, ws := range workspaces {
		app.WaitFor("id:ws-row-"+ws, 5*time.Second)
		app.Press("id:ws-row-" + ws)
		fixture.WaitState(t, app, 5*time.Second, func() bool { return st.SelectedWorkspaceID.GetUntracked() == ws })
		app.Press("id:workbench-terminal")
		app.WaitFor("id:terminal-dock >> id:terminal-active", 10*time.Second)
		fixture.WaitState(t, app, 10*time.Second, func() bool {
			id := st.ActiveTerminalID.GetUntracked()
			terminals[ws] = id
			return id != "" && id != terminals[workspaces[0]] || ws == workspaces[0] && id != ""
		})
	}
	for _, ws := range []string{workspaces[0], workspaces[1], workspaces[0]} {
		app.Press("id:ws-row-" + ws)
		app.WaitFor("id:terminal-dock >> id:terminal-tab-"+terminals[ws], 10*time.Second)
		app.WaitFor("id:terminal-dock >> id:terminal-active", 5*time.Second)
	}
}

// NarrowWindow makes the window as narrow as it goes with a file open: it stays an editor's window, and wide again it is as before.
func NarrowWindow(t *testing.T) {
	app, d, st := start(t, 1440, 900)
	openDemo(t, app, d)
	app.Press("id:explorer-file-main.go")
	app.WaitFor("id:workbench-tools >> id:tab-editor", 5*time.Second)
	app.Resize(desktop.ADE.Limits.MinWidth, 700)
	app.Settle()
	app.Screenshot("workbench/12-narrow")
	if app.Exists("id:desktop-tool-rail") || !app.Exists("id:ws-new-tab") {
		t.Error("the narrow window needs the tool menu without the rail")
	}
	search, header, review := app.Find("id:workbench-command").WindowFrame(), app.Find("id:ws-header").WindowFrame(), app.Find("id:workbench-review").WindowFrame()
	if search.Origin.X+search.Size.Width > header.Origin.X+1 || header.Origin.X+header.Size.Width > review.Origin.X+1 || header.Size.Width < 360 {
		t.Fatalf("workspace header %+v between search %+v and review %+v", header, search, review)
	}
	if !app.Exists("id:ade-console") || !app.Exists("id:primary-pane-host") {
		t.Fatal("the conversation is gone from a narrow window")
	}
	config, mic := app.Find("id:composer-config-face").WindowFrame(), app.Find("id:composer-mic").WindowFrame()
	if config.Size.Width <= 0 || mic.Size.Width <= 0 || config.Origin.X+config.Size.Width > mic.Origin.X+1 {
		t.Fatalf("composer controls at minimum width: config %+v, microphone %+v", config, mic)
	}
	if app.Exists("id:composer-mode-label") {
		t.Fatal("permission badge crowds the model button in a narrow split")
	}
	app.Press("id:composer-config")
	fixture.WaitState(t, app, 3*time.Second, st.Chat.ConfigOpen.GetUntracked)
	app.Key("escape")
	fixture.WaitState(t, app, 3*time.Second, func() bool { return !st.Chat.ConfigOpen.GetUntracked() })
	app.Type("id:session-composer", "Describe main.go")
	app.Key("enter")
	app.WaitFor("id:session-conversation >> text:Received prompt: Describe main.go", 15*time.Second)
	app.Resize(1440, 900)
	app.Settle()
	chatInTheMiddle(t, app, st, "workbench-tools")
}

// Light takes the light appearance's pictures.
func Light(t *testing.T) {
	app, d, st := start(t, 1440, 900, fixture.EnglishStorage(map[string]string{"kaji.appearance": `{"version":0,"value":"light"}`}))
	openDemo(t, app, d)
	app.Press("id:workbench-review")
	app.WaitFor("id:pane-diff", 5*time.Second)
	app.Press("id:workbench-terminal")
	app.WaitFor("id:terminal-dock", 5*time.Second)
	app.Settle()
	chatInTheMiddle(t, app, st, "workbench-tools")
	app.Screenshot("workbench/08-light")
}

// StartProfile opens the first terminal from the draft page. Revealing the dock must not start a second shell.
func StartProfile(t *testing.T) {
	if _, err := os.Stat("/bin/sh"); err != nil {
		t.Skip("requires a POSIX shell")
	}
	app, d, st := start(t, 1280, 820)
	openDemo(t, app, d)
	cl := fixture.DialTestDaemon(t, d)
	cfg, err := cl.GetDaemonConfig(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	cfg.TerminalProfiles = append(cfg.TerminalProfiles, protocol.TerminalProfile{ID: "review", Name: "Review", Shell: "/bin/sh"})
	if _, err := cl.SetDaemonConfig(t.Context(), cfg); err != nil {
		t.Fatal(err)
	}
	app.Press("id:workbench-new-chat")
	app.WaitFor("id:start-btn-new-terminal-profile", 5*time.Second)
	app.Press("id:start-btn-new-terminal-profile")
	app.WaitFor("id:start-terminal-profile-review", 5*time.Second)
	app.Press("id:start-terminal-profile-review")
	app.WaitFor("id:terminal-dock >> id:terminal-active", 10*time.Second)
	fixture.WaitState(t, app, 5*time.Second, func() bool { return st.ActiveTerminalID.GetUntracked() != "" && !st.TerminalStarting() })
	app.Settle()
	ws := fixture.ReadState(app, st.SelectedWorkspaceID.GetUntracked)
	terms, err := cl.ListTerminals(t.Context(), ws)
	if err != nil {
		t.Fatal(err)
	}
	if len(terms) != 1 || terms[0].Shell != "/bin/sh" || terms[0].ID != fixture.ReadState(app, st.ActiveTerminalID.GetUntracked) {
		t.Fatalf("terminals after picking the shell = %+v", terms)
	}
}
