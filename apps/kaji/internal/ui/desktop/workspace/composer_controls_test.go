//go:build !js && !android

package workspace

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/base/dragdrop"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/nsgo-dev/nsgo/ui/chat"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestComposerSaysWhatReturnDoes(t *testing.T) {
	var s *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		always := func() bool { return true }
		return dragdrop.Area{Children: []core.Node{ComposerDock(cx, s, nil, always, always, nil)}}
	}, nsgotest.Size(900, 400), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Locale: "en"}), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	levels := []protocol.AgentSelectOption{{ID: "low", Label: "Low"}, {ID: "high", Label: "High"}}
	modes := []protocol.SessionMode{{ID: "default", Label: "Ask first"}}
	app.Post(func() {
		s.Providers.Set([]protocol.ProviderSnapshotEntry{
			{Provider: "steers", Label: "Harbor", Enabled: true, Steers: true, Modes: modes, Models: []protocol.AgentModelDefinition{
				{ID: "deep", Label: "Deep", ThinkingOptions: levels}, {ID: "one", Label: "One", ThinkingOptions: levels[:1]}, {ID: "plain", Label: "Plain"}}},
			{Provider: "queues", Label: "Quay", Enabled: true, Modes: modes},
		})
		s.Workspaces.Set([]protocol.Workspace{{ID: "w", Title: "Harbor", Cwd: "/work"}})
		s.SelectedWorkspaceID.Set("w")
		s.ComposerProvider.Set("steers")
		s.ComposerMode.Set("default")
		s.ComposerModel.Set("deep")
		s.ComposerThinking.Set("high")
	})
	says := func(want string) {
		t.Helper()
		app.Settle()
		if got := app.Find("id:session-composer-input").Input.Placeholder; got != want {
			t.Errorf("the composer says %q, want %q", got, want)
		}
	}
	agent := func(provider string, status protocol.SessionStatus, asks ...protocol.SessionPermissionRequest) {
		app.Post(func() {
			s.Sessions.Set([]protocol.SessionSnapshot{{ID: "a", WorkspaceID: "w", Provider: provider, Status: status, PendingPermissions: asks}})
		})
	}

	const idle, queues = "Ask a session to work on this workspace...", "↩ queues a message for after this turn"
	says(idle)
	app.Post(func() { s.SelectedSessionID.Set("a") })
	agent("steers", protocol.SessionStatusIdle)
	says(idle)
	agent("steers", protocol.SessionStatusRunning)
	says("↩ queues a message, ⌘↩ steers the running turn")
	app.Post(func() { s.Shell.SetShortcut("composer.send.alternate", "mod+shift+j") })
	says("↩ queues a message, ⇧⌘J steers the running turn")
	app.Post(func() { s.Shell.SetShortcut("composer.send.alternate", "") })
	says(queues)
	app.Post(func() { s.Shell.ResetShortcut("composer.send.alternate") })
	// The menu names what the alternate way to send does with each of them.
	sends := func(want string) {
		t.Helper()
		app.Press("id:composer-send-options")
		app.WaitFor("id:composer-send-steer >> text:"+want, 3*time.Second)
		app.Key("escape")
		app.WaitForGone("id:composer-send-steer", 3*time.Second)
	}
	sends("Steer running turn")
	agent("queues", protocol.SessionStatusRunning)
	says(queues)
	sends("Run right after this turn")
	// With "Press Enter to send" off, Return starts a line, and the text names the key that sends.
	app.Post(func() { _ = s.EnterToSend.Set(false) })
	says("⌘↩ queues a message for after this turn")
	agent("steers", protocol.SessionStatusRunning)
	says("⌘↩ steers the running turn")
	app.Post(func() { s.Shell.SetShortcut("composer.send.alternate", "") })
	says(idle)
	app.Post(func() { s.Shell.ResetShortcut("composer.send.alternate"); _ = s.EnterToSend.Set(true) })
	agent("steers", protocol.SessionStatusRunning, protocol.SessionPermissionRequest{ID: "p", SessionID: "a", ToolName: "Bash"})
	says("Type a reason and send to deny")

	for _, tc := range []struct{ model, thinking, want string }{
		{"deep", "high", "Harbor · Deep · High · Ask first"},
		{"deep", "", "Harbor · Deep · Ask first"},
		{"one", "low", "Harbor · One · Ask first"},
		{"plain", "high", "Harbor · Plain · Ask first"},
	} {
		app.Post(func() { s.ComposerModel.Set(tc.model); s.ComposerThinking.Set(tc.thinking) })
		app.Settle()
		if got := app.Find("id:composer-config-face >> text:/^Harbor/").Text; got != tc.want {
			t.Errorf("model %s, thinking %q: the chip says %q, want %q", tc.model, tc.thinking, got, tc.want)
		}
	}
}

// TestDesktopSessionStart exercises the same conversation column and dock at two widths.
func TestDesktopSessionStart(t *testing.T) {
	var s *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.UseWorkbench()
		s.Workspaces.Set([]protocol.Workspace{{ID: "harbor", Title: "Harbor", Cwd: "/projects/harbor"}})
		s.SelectedWorkspaceID.Set("harbor")
		s.ActiveNav.Set(state.NavWorkspace)
		s.ActivePane.Set(state.PaneChat)
		s.ComposerProvider.Set("claude")
		s.ExplorerOpen.Set(false)
		s.ExplorerTab.Set("ports")
		conv := chat.NewConversationState(cx)
		c := workspace.NewSessionConversation(cx, s, s.SelectedSessionID.Get, conv)
		return dragdrop.Area{Children: []core.Node{
			documentTabs(cx, s, c),
			chatPane(cx, s, c),
			ComposerDock(cx, s, conv, func() bool { return true }, func() bool { return false }, nil),
		}}
	}, nsgotest.Size(760, 720), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Locale: "en"}), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.WaitFor("id:session-composer-input", 5*time.Second)
	app.Settle()
	app.Screenshot("session-start/01-workspace")
	const files, terminal = "id:session-start-files", "id:session-start-terminal"
	if got := app.Find("id:session-start-folder").Text; got != "/projects/harbor" {
		t.Fatalf("new session folder is %q", got)
	}
	for _, id := range []string{files, terminal, "id:session-start-review", "id:composer-workspace", "id:composer-branch"} {
		if app.Exists(id) {
			t.Fatalf("new conversation repeats %s", id)
		}
	}
	app.Post(func() { s.ComposerProvider.Set("demo") })
	app.Settle()
	app.Screenshot("session-start/02-demo")
	app.Resize(330, 620)
	app.Settle()
	app.Screenshot("session-start/03-narrow")
	box := app.Find("id:session-composer-input").WindowFrame()
	for _, id := range []string{"id:session-start-copy", "id:session-start-folder"} {
		r := app.Find(id).WindowFrame()
		if r.Origin.X < 0 || r.Origin.X+r.Size.Width > 330 || r.Origin.Y+r.Size.Height > box.Origin.Y {
			t.Fatalf("%s is outside the narrow conversation: %+v", id, r)
		}
	}
	app.Find("text:Inspect project structure")
	app.Type("id:session-composer-input", "Keep my draft")
	app.Post(func() { s.ExplorerOpen.Set(true) })
	app.Settle()
	if got := app.Find("id:session-composer-input").Text; got != "Keep my draft" {
		t.Fatalf("opening files left draft %q", got)
	}
}

func TestDesktopQuickControls(t *testing.T) {
	var s *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.UseWorkbench()
		motion.Flat.Provide(cx, s.Workbench)
		s.Workspaces.Set([]protocol.Workspace{{ID: "one", Title: "Harbor", Cwd: "/projects/harbor", Branch: "release"}, {ID: "two", Title: "Beacon", Cwd: "/projects/beacon"}})
		s.SelectedWorkspaceID.Set("one")
		s.ActiveNav.Set(state.NavWorkspace)
		s.ActivePane.Set(state.PaneChat)
		s.Providers.Set([]protocol.ProviderSnapshotEntry{{Provider: "harbor", Label: "Harbor", Enabled: true, Models: []protocol.AgentModelDefinition{{ID: "deep", Label: "Deep", ThinkingOptions: []protocol.AgentSelectOption{{ID: "low", Label: "Low"}, {ID: "high", Label: "High"}}}, {ID: "plain", Label: "Plain"}}}})
		s.ComposerProvider.Set("harbor")
		s.ComposerModel.Set("deep")
		s.ComposerThinking.Set("low")
		conv := chat.NewConversationState(cx)
		c := workspace.NewSessionConversation(cx, s, s.SelectedSessionID.Get, conv)
		colors := ui.ColorsOf(cx)
		return dragdrop.Area{Children: []core.Node{core.View{
			Style:     core.Style{Direction: core.Row, FlexGrow: 1},
			StyleFunc: func() core.Style { return core.Style{Background: colors.Surface()} },
			Children: []core.Node{
				core.View{Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0)}, Children: []core.Node{
					documentTabs(cx, s, c), chatPane(cx, s, c), ComposerDock(cx, s, conv, func() bool { return true }, func() bool { return false }, nil)}},
				core.Show{When: func() bool { return toolRailVisible(cx, s) }, Then: func(cx *core.Scope) core.Node { return desktopToolRail(cx, s) }},
			}}}}
	}, nsgotest.Size(1100, 710), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Locale: "en"}))
	app.Settle()
	if app.Exists("id:ws-new-tab") || !app.Exists("id:rail-tools") {
		t.Fatal("wide workspaces must have only the tool rail")
	}
	app.Resize(1099, 710)
	app.Settle()
	if !app.Exists("id:ws-new-tab") || app.Exists("id:rail-tools") {
		t.Fatal("narrow workspaces must have only the tools menu")
	}
	app.Resize(1100, 710)
	app.Settle()
	app.Press("id:composer-config")
	app.Settle()
	if app.Exists("id:composer-thinking") {
		t.Error("configuration repeats the visible effort picker")
	}
	app.Key("escape")
	app.Settle()
	app.Press("id:composer-effort")
	app.Settle()
	app.Press("id:composer-effort-high")
	app.Settle()
	app.Post(func() {
		if s.ComposerThinking.GetUntracked() != "high" {
			t.Error("effort was not applied")
		}
	})
	app.Settle()
	app.Screenshot("workbench/controls")
	app.SetEnvironment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Locale: "en", Dark: true})
	app.Settle()
	app.Screenshot("workbench/dark")
	app.SetEnvironment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Locale: "en"})
	app.Settle()
	// Drain the graph read before a second press can toggle the pane again.
	pressPane := func(id string, want state.PaneKind) {
		t.Helper()
		app.Press("id:" + id)
		app.Settle()
		app.Post(func() {
			if got := s.SplitPane.GetUntracked(); got != want {
				t.Errorf("%s opened %q, want %q", id, got, want)
			}
		})
		app.Settle()
	}
	if app.Exists("id:session-start-review") || app.Exists("id:composer-branch") || app.Exists("id:composer-workspace") {
		t.Fatal("the composer duplicated the workbench navigation")
	}
	pressPane("rail-git", state.PaneGit)
	pressPane("rail-git", "")
	anchor := app.Find("id:rail-tools").WindowFrame()
	app.Press("id:rail-tools")
	app.WaitFor("id:rail-pin-browser", 3*time.Second)
	if app.Exists("id:rail-open-terminal") {
		t.Error("the toolbox repeats the terminal dock button")
	}
	app.Post(func() { s.Shell.ToggleTool(state.ToolTerminalDock) })
	app.WaitFor("id:rail-open-terminal", 3*time.Second)
	app.Post(func() { s.Shell.ToggleTool(state.ToolTerminalDock) })
	app.WaitForGone("id:rail-open-terminal", 3*time.Second)
	if app.Exists("id:rail-open-browser") {
		t.Fatal("the toolbox offered a second switch for a pinned tool")
	}
	app.Settle()
	app.Press("id:rail-pin-browser")
	app.Settle()
	if app.Exists("id:rail-browser") {
		t.Error("browser remained pinned")
	}
	app.Press("id:rail-pin-scripts")
	app.Settle()
	if app.Exists("id:rail-scripts") {
		t.Error("multi-pin kept scripts")
	}
	app.Press("id:rail-pin-scripts")
	app.Settle()
	app.Find("id:rail-scripts")
	if moved := app.Find("id:rail-tools").WindowFrame(); moved.Origin != anchor.Origin {
		t.Fatalf("toolbox moved from %+v to %+v", anchor, moved)
	}
	app.Screenshot("workbench/toolbox")
	pressPane("rail-open-browser", state.PaneBrowser)
	if app.Exists("id:rail-browser") {
		t.Error("opening a tool once must not re-pin it")
	}
	app.Post(func() { s.ComposerDraft.Set("keep this draft") })
	app.Settle()
	app.Post(func() { s.SelectWorkspace("two") })
	app.Settle()
	app.Post(func() {
		if s.SelectedWorkspaceID.GetUntracked() != "two" {
			t.Error("workspace did not switch")
		}
	})
	app.Settle()
	app.Post(func() { s.SelectWorkspace("one") })
	app.Settle()
	app.Post(func() {
		if s.ComposerDraft.GetUntracked() != "keep this draft" {
			t.Error("workspace switching lost the draft")
		}
	})
	app.Settle()
	app.Resize(340, 620)
	app.Settle()
	if app.Exists("id:composer-effort") || !app.Exists("id:composer-config") {
		t.Error("narrow composer must keep its full configuration menu")
	}
	app.Press("id:composer-config")
	app.Settle()
	app.Find("id:composer-thinking")
	app.Key("escape")
	app.Settle()
	app.Press("id:composer-insert")
	app.Settle()
	app.Find("id:btn-attach-file")
	app.Find("id:composer-command")
	app.Press("id:composer-mention")
	app.Settle()
	if got := app.Find("id:session-composer-input").Text; got != "keep this draft @" {
		t.Fatalf("narrow mention left %q", got)
	}
}

func TestDesktopWritingAndResume(t *testing.T) {
	var s *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.UseWorkbench()
		motion.Flat.Provide(cx, s.Workbench)
		s.Workspaces.Set([]protocol.Workspace{{ID: "harbor", Title: "Harbor", Cwd: "/projects/harbor", Branch: "release"}, {ID: "other", Title: "Other"}})
		s.SelectedWorkspaceID.Set("harbor")
		s.ActiveNav.Set(state.NavWorkspace)
		s.ActivePane.Set(state.PaneChat)
		s.ComposerProvider.Set("claude")
		now := cx.Now()
		s.Sessions.Set([]protocol.SessionSnapshot{
			{ID: "plan", WorkspaceID: "harbor", Archived: true, Title: "Plan the release", UpdatedAt: now.Add(-18 * time.Minute)},
			{ID: "audit", WorkspaceID: "harbor", Archived: true, LastUserText: "Check the export", UpdatedAt: now.Add(-3 * time.Minute)},
			{ID: "child", WorkspaceID: "harbor", ParentSessionID: "plan", Title: "Child"},
			{ID: "lint", WorkspaceID: "harbor", Archived: true, Title: "Check formatting", UpdatedAt: now.Add(-42 * time.Minute)},
			{ID: "report", WorkspaceID: "harbor", Archived: true, Title: "Prepare report", UpdatedAt: now.Add(-120 * time.Minute)},
			{ID: "live", WorkspaceID: "harbor", Title: "Live"},
			{ID: "other", WorkspaceID: "other", Title: "Other"},
		})
		conv := chat.NewConversationState(cx)
		c := workspace.NewSessionConversation(cx, s, s.SelectedSessionID.Get, conv)
		return dragdrop.Area{Children: []core.Node{documentTabs(cx, s, c), chatPane(cx, s, c), ComposerDock(cx, s, conv, func() bool { return true }, func() bool { return false }, nil)}}
	}, nsgotest.Size(760, 720), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Locale: "en"}))
	const input = "id:session-composer-input"
	app.Settle()
	app.Screenshot("writing/resume")
	app.Post(func() {
		s.DaemonConfig.Set(protocol.DaemonConfig{TerminalProfiles: []protocol.TerminalProfile{{ID: "default", Name: "Default", Default: true}, {ID: "login", Name: "Login shell"}}})
	})
	app.Settle()
	app.Press("id:start-btn-new-terminal-profile")
	app.Settle()
	app.Find("id:start-terminal-profile-login")
	app.Screenshot("writing/shell")
	app.Key("escape")
	app.Settle()
	app.Post(func() { s.DaemonConfig.Set(protocol.DaemonConfig{}) })
	app.Settle()
	app.Press("id:composer-mention")
	app.Settle()
	if got := app.Find(input).Text; got != "@" {
		t.Fatalf("mention inserted %q", got)
	}
	app.Key("escape")
	app.Focus(input)
	app.Key("cmd+a")
	app.Key("backspace")
	app.Settle()
	app.Press("id:composer-command")
	app.Settle()
	if got := app.Find(input).Text; got != "/" {
		t.Fatalf("slash inserted %q", got)
	}
	app.Key("escape")
	app.Focus(input)
	app.Key("cmd+a")
	app.Key("backspace")
	app.Settle()
	app.Type(input, "Ship the release")
	app.Press("id:composer-large")
	app.Settle()
	app.Screenshot("writing/expanded")
	app.Focus(input)
	app.Key("cmd+a")
	app.Settle()
	app.Press("id:writing-bold")
	app.Settle()
	if got := app.Find(input).Text; got != "**Ship the release**" {
		t.Fatalf("formatted draft %q", got)
	}
	// The text is still selected, so another action adds to it instead of taking its place.
	app.Press("id:writing-italic")
	app.Settle()
	if got := app.Find(input).Text; got != "***Ship the release***" {
		t.Fatalf("a second action left %q", got)
	}
	// Without a selection the actions follow each other between their marks.
	app.Focus(input)
	app.Key("cmd+a")
	app.Key("backspace")
	app.Settle()
	for _, id := range []string{"bold", "code"} {
		app.Press("id:writing-" + id)
		app.Settle()
	}
	if got := app.Find(input).Text; got != "**``**" {
		t.Fatalf("actions at a caret left %q", got)
	}
	app.Focus(input)
	app.Key("cmd+a")
	app.Key("backspace")
	app.Type(input, "**Ship the release**")
	app.Settle()
	frame := app.Find("id:writing-tools").WindowFrame()
	app.Press("id:writing-preview")
	app.Settle()
	app.Find("id:writing-rendered")
	app.Screenshot("writing/preview")
	if got := app.Find("id:writing-tools").WindowFrame(); got != frame {
		t.Fatalf("preview moved toolbar from %v to %v", frame, got)
	}
	app.Press("id:writing-source")
	app.Settle()
	if got := app.Find(input).Text; got != "**Ship the release**" {
		t.Fatalf("preview changed draft %q", got)
	}
	app.Resize(330, 620)
	app.Settle()
	if b := app.Find("id:writing-preview").WindowFrame(); b.Origin.X+b.Size.Width > 330 {
		t.Fatal("preview outside narrow editor")
	}
	app.Press("id:composer-large")
	app.Resize(760, 720)
	app.Settle()
	if app.Exists("id:writing-bold") {
		t.Fatal("toolbar outlived expanded editor")
	}
	for _, id := range []string{"live", "child", "other"} {
		if app.Exists("id:resume-" + id) {
			t.Fatalf("unexpected recent session %s", id)
		}
	}
	if app.Find("id:resume-audit").WindowFrame().Origin.Y >= app.Find("id:resume-plan").WindowFrame().Origin.Y {
		t.Fatal("recent sessions must be newest first")
	}
	if app.Exists("id:resume-report") {
		t.Fatal("history not collapsed")
	}
	app.Press("id:resume-more")
	app.Settle()
	app.Find("id:resume-report")
	app.Press("id:resume-more")
	app.Settle()
	if app.Exists("id:resume-report") {
		t.Fatal("history did not collapse")
	}
	app.Press("id:resume-plan")
	app.Settle()
	app.Post(func() {
		if s.SelectedSessionID.GetUntracked() != "plan" {
			t.Error("recent session was not opened")
		}
		s.StartNewSessionDraft()
	})
	app.Settle()
	if got := app.Find(input).Text; got != "**Ship the release**" {
		t.Fatalf("resume lost draft %q", got)
	}
}

func TestWritingSelection(t *testing.T) {
	for _, tt := range []struct {
		id, text  string
		selection core.TextRange
		want      string
		next      core.TextRange
	}{
		{"bold", "𠮷田さん", core.TextRange{Start: 3, End: 0}, "**𠮷田**", core.TextRange{Start: 2, End: 5}},
		{"ordered", "one\ntwo\n", core.TextRange{Start: 0, End: 8}, "1. one\n2. two\n", core.TextRange{Start: 3, End: 14}},
		{"link", "site", core.TextRange{Start: 0, End: 4}, "[site]()", core.TextRange{Start: 7, End: 7}},
		{"task", "标题", core.TextRange{Start: 2, End: 2}, "\n- [ ] ", core.TextRange{Start: 9, End: 9}},
		{"code", "", core.TextRange{}, "``", core.TextRange{Start: 1, End: 1}},
	} {
		t.Run(tt.id, func(t *testing.T) {
			for _, a := range writingActions {
				if a.id != tt.id {
					continue
				}
				got, next := a.edit(tt.text, tt.selection)
				if got != tt.want || next != tt.next {
					t.Fatalf("edit = %q %+v, want %q %+v", got, next, tt.want, tt.next)
				}
				return
			}
			t.Fatalf("missing action %s", tt.id)
		})
	}
}

// A workspace with only archived conversations still has history to read.
func TestDesktopArchivedHistory(t *testing.T) {
	var s *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.UseWorkbench()
		motion.Flat.Provide(cx, s.Workbench)
		s.Workspaces.Set([]protocol.Workspace{{ID: "w", Title: "Harbor", Cwd: "/projects/harbor", Branch: "release"}, {ID: "other", Title: "Marina", Cwd: "/projects/marina"}})
		s.SelectedWorkspaceID.Set("w")
		s.ActiveNav.Set(state.NavWorkspace)
		s.ActivePane.Set(state.PaneChat)
		s.ComposerProvider.Set("claude")
		now := cx.Now()
		s.Sessions.Set([]protocol.SessionSnapshot{
			{ID: "review", WorkspaceID: "w", Archived: true, Title: "Review the release checklist", LastUserText: "Check the release notes", UpdatedAt: now.Add(-time.Hour)},
			{ID: "layout", WorkspaceID: "w", Archived: true, LastUserText: "Compare the two layouts", UpdatedAt: now.Add(-2 * time.Hour)},
			{ID: "other", WorkspaceID: "other", Archived: true, Title: "Report", UpdatedAt: now},
		})
		s.TimelineView("review").Loaded.Set(true)
		conv := chat.NewConversationState(cx)
		c := workspace.NewSessionConversation(cx, s, s.SelectedSessionID.Get, conv)
		return dragdrop.Area{Children: []core.Node{documentTabs(cx, s, c), chatPane(cx, s, c), ComposerDock(cx, s, conv, func() bool { return true }, func() bool { return false }, nil)}}
	}, nsgotest.Size(800, 760), nsgotest.Idiom(core.IdiomDesktop))
	app.Settle()
	app.Screenshot("history/start")
	app.Find("id:resume-review")
	app.Find("id:resume-layout")
	if app.Exists("id:resume-other") || app.Exists("id:resume-split-review") {
		t.Fatal("history offered another workspace or a split for an archive")
	}
	app.Press("id:resume-review")
	app.Settle()
	app.Find("id:session-archived-callout")
	app.Find("id:session-tab-review")
	app.Press("id:workbench-new-chat")
	app.Settle()
	app.Find("id:resume-review")
	if app.Exists("id:session-tab-review") {
		t.Fatal("an archived session stayed in the active tabs")
	}
}

func TestDesktopSessionStartStaysPut(t *testing.T) {
	opts := []nsgotest.Option{nsgotest.Size(800, 760), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`})}
	// Native windows run their own display clock. The headless animator can also inspect the frames before it settles.
	if nsgotest.Target() == "" {
		opts = append(opts, nsgotest.ManualFrames())
	}
	var s *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.UseWorkbench()
		motion.Flat.Provide(cx, s.Workbench)
		s.Workspaces.Set([]protocol.Workspace{{ID: "w", Title: "Harbor", Cwd: "/projects/harbor", Branch: "release"}, {ID: "other", Title: "Marina", Cwd: "/projects/marina", Branch: "release"}})
		s.SelectedWorkspaceID.Set("w")
		s.ActiveNav.Set(state.NavWorkspace)
		s.ActivePane.Set(state.PaneChat)
		s.ComposerProvider.Set("claude")
		s.Sessions.Set([]protocol.SessionSnapshot{
			{ID: "plan", WorkspaceID: "w", Provider: "claude", Title: "Plan the next release"},
			{ID: "audit", WorkspaceID: "w", Provider: "demo", Title: "Audit"},
			{ID: "notes", WorkspaceID: "w", Provider: "claude", Title: "Release notes"},
			{ID: "build", WorkspaceID: "w", Provider: "claude", Title: "Build"},
			{ID: "previous1", WorkspaceID: "w", Archived: true, Title: "Review fixes"},
			{ID: "previous2", WorkspaceID: "w", Archived: true, Title: "Prepare changelog"},
			{ID: "previous3", WorkspaceID: "w", Archived: true, Title: "Check release date"},
			{ID: "previous4", WorkspaceID: "w", Archived: true, Title: "Publish notes"},
		})
		for _, id := range []string{"plan", "audit"} {
			s.TimelineView(id).Loaded.Set(true)
		}
		conv := chat.NewConversationState(cx)
		c := workspace.NewSessionConversation(cx, s, s.SelectedSessionID.Get, conv)
		return dragdrop.Area{Children: []core.Node{documentTabs(cx, s, c), splitDropTarget(cx, s, s.ActivePane.Get, chatPane(cx, s, c)), ComposerDock(cx, s, conv, func() bool { return true }, func() bool { return false }, nil)}}
	}, opts...)
	app.Settle()
	app.Find("id:resume-more")
	if app.Exists("id:resume-plan") || !app.Exists("id:session-tab-plan") {
		t.Fatal("an open tab appeared in the archive")
	}
	app.Screenshot("anchor/draft")
	frames := func() [3]core.Bounds {
		return [3]core.Bounds{app.Find("id:session-start-mark").WindowFrame(), app.Find("id:session-start-folder").WindowFrame(), app.Find("id:session-start-copy").WindowFrame()}
	}
	first := frames()
	check := func(name string) {
		t.Helper()
		app.Settle()
		// WindowFrame alone misses the transform applied to the entire pane during a switch.
		for _, step := range []time.Duration{0, 16 * time.Millisecond, 48 * time.Millisecond, 160 * time.Millisecond} {
			app.Advance(step)
			style := app.Animated("id:primary-pane-host")
			if style.Transform.TranslateY != 0 || style.Opacity != 1 {
				t.Errorf("%s animated the conversation: y=%.2f opacity=%.3f", name, style.Transform.TranslateY, style.Opacity)
			}
		}
		got := frames()
		if got != first {
			t.Errorf("%s moved the start panel from %+v to %+v", name, first, got)
		}
	}
	app.Press("id:resume-more")
	check("expand history")
	for _, id := range []string{"plan", "audit", "plan"} {
		app.Press("id:session-tab-" + id)
		app.Post(func() {
			if s.SelectedSessionID.GetUntracked() != id {
				t.Errorf("did not switch to %s", id)
			}
		})
		check(id)
		if id == "audit" {
			app.Screenshot("anchor/examples")
		}
	}
	app.Press("id:workbench-new-chat")
	check("new chat")
	app.Find("id:resume-more")
	app.Post(func() { s.SelectWorkspace("other") })
	check("switch workspace")
	if got := app.Find("id:session-start-folder").Text; got != "/projects/marina" {
		t.Fatalf("workspace switch showed %q", got)
	}
}
