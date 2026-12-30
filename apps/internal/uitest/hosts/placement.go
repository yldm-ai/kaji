//go:build !js

package hosts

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
	"github.com/yldm-ai/kaji/apps/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// startShops starts two computers with the project shop, of which the first one is linked to the second as Build Server and is as busy as the first CPU reading.
func startShops(ctx context.Context, t *testing.T, laptopCPU, buildCPU float64) (laptop, build *server.Daemon, cl *client.Client, link protocol.ConnectedHost) {
	t.Helper()
	t.Setenv("SHELL", "/bin/sh")
	home := t.TempDir()
	t.Setenv("HOME", home)
	origin := filepath.Join(home, "shop.git")
	fixture.RunGitT(t, home, "init", "--quiet", "--bare", "-b", "main", origin)
	start := func(name string, cpu float64) *server.Daemon {
		repo := filepath.Join(home, name, "shop")
		fixture.RunGitT(t, home, "clone", "--quiet", origin, repo)
		if name == "laptop" {
			fixture.RunGitT(t, repo, "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "--quiet", "--allow-empty", "-m", "Start")
			fixture.RunGitT(t, repo, "push", "--quiet", "origin", "main")
		}
		d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", MachineLoad: func() protocol.MachineStatus {
			total, free := uint64(32<<30), uint64(24<<30)
			return protocol.MachineStatus{Cores: 8, CPUBusyPercent: &cpu, MemoryTotal: &total, MemoryAvailable: &free}
		}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(d.Close)
		if _, err := fixture.DialTestDaemon(t, d).CreateProject(ctx, protocol.CreateProjectRequest{Path: repo}); err != nil {
			t.Fatal(err)
		}
		return d
	}
	laptop, build = start("laptop", laptopCPU), start("build", buildCPU)
	cl = fixture.DialTestDaemon(t, laptop)
	var err error
	link, err = cl.AddHubHost(ctx, protocol.ConnectedHost{Name: "Build Server", URL: build.WSURL()})
	if err != nil {
		t.Fatal(err)
	}
	return laptop, build, cl, link
}

// PhoneSendsToAChosenComputer starts a session from a phone on the busier of two computers because the user chose it, once from the new conversation and once from the page of that computer. The phone stays connected where it is, and the choice counts for one session.
func PhoneSendsToAChosenComputer(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	t.Cleanup(cancel)
	laptop, build, cl, link := startShops(ctx, t, 5, 40)
	fixture.UseDemoProvider(t, cl)
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: laptop.WSURL(), SkipFirstRun: true})
		return fixture.Phone.Of(cx, st)
	}, nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone), fixture.EnglishStorage(nil))
	app.WaitUntil(20*time.Second, func() bool {
		app.Advance(time.Second)
		return app.Exists("id:tab-bar") && app.Enabled("id:compose-key")
	})
	remote := fixture.DialTestDaemon(t, build)
	send := func(text string, want int) {
		t.Helper()
		app.Type("id:home-dispatch-input", text)
		app.WaitUntil(20*time.Second, func() bool { return app.Enabled("id:home-dispatch-send") })
		app.Press("id:home-dispatch-send")
		app.WaitUntil(30*time.Second, func() bool {
			app.Advance(time.Second)
			list, err := remote.ListWorkspaces(ctx, true)
			return err == nil && len(list) == want
		})
		if list, err := cl.ListWorkspaces(ctx, true); err != nil || len(list) != 0 {
			t.Errorf("the laptop has %d workspaces, %v", len(list), err)
		}
	}

	app.Press("id:compose-key")
	app.WaitFor("id:compose-host", 10*time.Second)
	// The team's bot leads what runs on its own computer. Elsewhere a provider does.
	app.WaitFor("id:compose-to >> text:Kaji", 10*time.Second)
	bots, err := cl.ListBots(ctx)
	if err != nil || len(bots) != 1 {
		t.Fatalf("the laptop has the bots %+v, %v", bots, err)
	}
	lead := "id:compose-to-bot-" + bots[0].ID
	app.WaitFor(lead, 5*time.Second)
	app.ScrollIntoView("id:compose-host")
	app.Press("id:compose-host")
	app.WaitFor("id:compose-host-"+link.ID, 10*time.Second)
	app.Settle()
	app.Screenshot("chosen-computer/sheet")
	app.Press("id:compose-host-" + link.ID)
	app.WaitFor("id:compose-host >> text:Build Server", 5*time.Second)
	app.WaitFor("id:compose-to-session-demo", 5*time.Second)
	if app.Exists(lead) || app.Exists("id:compose-to-staff-"+bots[0].ID) {
		t.Error("a bot of the laptop is offered for work on another computer")
	}
	app.Settle()
	app.Screenshot("chosen-computer/compose")
	send("Say hello", 1)

	fixture.PressMobileTab(app, "tab-hosts")
	app.WaitFor("id:host-card-"+link.ID, 10*time.Second)
	app.Press("id:host-card-" + link.ID)
	app.WaitFor("id:host-start", 10*time.Second)
	app.Settle()
	app.Screenshot("chosen-computer/host")
	app.Press("id:host-start")
	app.WaitFor("id:compose-host >> text:Build Server", 10*time.Second)
	send("Say hello again", 2)

	// The next one goes where the least runs again.
	app.Back()
	app.WaitFor("id:tab-bar", 10*time.Second)
	app.Press("id:compose-key")
	app.WaitFor("id:compose-host >> text:Automatic", 10*time.Second)
	app.WaitFor("id:compose-to-session-demo", 5*time.Second)
	// What says where the last task went leaves the choice of the next computer free.
	apart := func(id string) {
		t.Helper()
		app.Settle()
		// It slides in, and only its place at rest counts.
		notice, choice := app.WaitFor("id:home-placed", 5*time.Second).Bounds(), app.Find(id).Bounds()
		if notice.Origin.Y < choice.Origin.Y+choice.Size.Height && choice.Origin.Y < notice.Origin.Y+notice.Size.Height {
			t.Errorf("the notice at %v covers %s at %v", notice, id, choice)
		}
	}
	apart("id:compose-host")
	app.ScrollIntoView("id:compose-host")
	app.Press("id:compose-host")
	here := "id:compose-host-" + fixture.ReadState(app, st.ActiveHostID.Get)
	app.WaitFor(here, 10*time.Second)
	apart(here)
	app.Post(func() { st.Home.SetModel("kaji-fast") })
	app.Press(here)
	app.WaitFor(lead, 5*time.Second)
	if fixture.ReadState(app, st.Home.ConfigChosen) {
		t.Error("the bot got the model picked for another computer")
	}
}

// PhoneWorksInAProjectElsewhere starts a session from a phone in a project that only another computer has, with a file and from that project's branches, and opens it from the Spaces page.
func PhoneWorksInAProjectElsewhere(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	t.Cleanup(cancel)
	laptop, build, _, link := startShops(ctx, t, 5, 40)
	remote := fixture.DialTestDaemon(t, build)
	books := filepath.Join(t.TempDir(), "books")
	if err := os.MkdirAll(books, 0o755); err != nil {
		t.Fatal(err)
	}
	fixture.RunGitT(t, books, "init", "--quiet", "-b", "main")
	fixture.RunGitT(t, books, "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "--quiet", "--allow-empty", "-m", "Start")
	fixture.RunGitT(t, books, "branch", "second-edition")
	project, err := remote.CreateProject(ctx, protocol.CreateProjectRequest{Path: books})
	if err != nil {
		t.Fatal(err)
	}
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: laptop.WSURL(), SkipFirstRun: true})
		return fixture.Phone.Of(cx, st)
	}, nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone), fixture.EnglishStorage(nil))
	app.WaitUntil(20*time.Second, func() bool {
		app.Advance(time.Second)
		return app.Exists("id:tab-bar") && app.Enabled("id:compose-key")
	})
	home := fixture.ReadState(app, st.ActiveHostID.Get)

	// The clone of the shop there is not listed, because the shop on this computer runs there too.
	app.Press("id:compose-key")
	app.WaitFor("id:home-project", 10*time.Second)
	app.Type("id:home-dispatch-input", "Proofread")
	app.Press("id:home-project")
	row := "id:home-project-" + state.RemoteHostKey(link.ID, project.ID)
	app.WaitFor(row+" >> text:Build Server", 20*time.Second)
	projects, err := remote.ListProjects(ctx)
	if err != nil || len(projects) != 2 {
		t.Fatalf("the build server has %d projects, %v", len(projects), err)
	}
	for _, p := range projects {
		if p.ID == project.ID {
			continue
		}
		// It is there until the app has read the projects of this computer.
		if again := "id:home-project-" + state.RemoteHostKey(link.ID, p.ID); app.Exists(again) {
			app.WaitUntil(10*time.Second, func() bool { return !app.Exists(again) })
		}
	}
	app.Settle()
	app.Screenshot("project-elsewhere/projects")
	app.Press(row)
	app.WaitFor("id:compose-host >> text:Build Server", 5*time.Second)
	if got := app.Find("id:home-dispatch-input").Text; got != "Proofread" {
		t.Errorf("the text stayed behind: %q", got)
	}
	app.Press("id:home-branch")
	app.WaitFor("id:home-worktree", 5*time.Second)
	if !fixture.ReadState(app, st.Home.Worktree.Get) {
		app.Press("id:home-worktree")
	}
	app.WaitFor("id:home-branch-item-second-edition", 10*time.Second)
	app.Press("id:home-branch-item-second-edition")
	notes := filepath.Join(t.TempDir(), "notes.txt")
	if err := os.WriteFile(notes, []byte("Chapter one"), 0o644); err != nil {
		t.Fatal(err)
	}
	app.Post(func() { st.Home.AttachFile(notes) })
	app.WaitUntil(20*time.Second, func() bool {
		return fixture.ReadState(app, func() bool { return len(st.Home.Attachments()) == 1 && !st.Home.Uploading() })
	})
	app.Settle()
	app.Screenshot("project-elsewhere/compose")
	att := fixture.ReadState(app, st.Home.Attachments)[0]
	if data, err := os.ReadFile(att.Path); err != nil || string(data) != "Chapter one" || !strings.HasPrefix(att.Path, project.Path) {
		t.Errorf("the file is %q at %s, %v", data, att.Path, err)
	}
	app.WaitUntil(20*time.Second, func() bool { return app.Enabled("id:home-dispatch-send") })
	app.Press("id:home-dispatch-send")
	var made []protocol.Workspace
	app.WaitUntil(30*time.Second, func() bool {
		app.Advance(time.Second)
		made, err = remote.ListWorkspaces(ctx, true)
		return err == nil && len(made) == 1
	})
	if w := made[0]; w.ProjectID != project.ID || w.BaseBranch != "second-edition" {
		t.Errorf("the workspace is of project %s, from %s", w.ProjectID, w.BaseBranch)
	}
	if fixture.ReadState(app, st.ActiveHostID.Get) != home {
		t.Error("the phone moved to the other computer")
	}

	// It is on the Spaces page under its computer, and opens from there.
	app.WaitUntil(20*time.Second, func() bool {
		app.Advance(time.Second)
		return !app.Exists("id:compose")
	})
	fixture.PressMobileTab(app, "tab-spaces")
	space := "id:host-ws-row-" + link.ID + "-" + made[0].ID
	app.WaitUntil(30*time.Second, func() bool { app.Advance(time.Second); return app.Exists(space) })
	if !app.Exists("id:spaces-this-host") {
		t.Error("the first computer has no name")
	}
	app.Settle()
	app.Screenshot("project-elsewhere/spaces")
	app.ScrollIntoView(space)
	app.Press(space)
	app.WaitUntil(30*time.Second, func() bool {
		app.Advance(time.Second)
		return fixture.ReadState(app, func() bool {
			return st.ServerInfo.Get().ServerID == build.ServerID() && st.SelectedWorkspaceID.Get() == made[0].ID
		})
	})
}

// AutomaticPlacement starts a task from Home on a busy computer that is connected to an idle one: the task goes to the idle one, the app stays where it is and says where the task went. The Hosts cards tell the load and what holds each computer back, and the Daemon settings change its limits.
func AutomaticPlacement(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	t.Cleanup(cancel)
	laptop, build, cl, link := startShops(ctx, t, 96, 12)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return fixture.Root(cx, state.BootOptions{DaemonURL: laptop.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
	}, nsgotest.Size(1280, 860), nsgotest.Idiom(core.IdiomDesktop), fixture.EnglishStorage(nil))
	app.WaitUntil(20*time.Second, func() bool {
		app.Advance(time.Second)
		return app.Exists("id:nav-settings")
	})
	app.Key("mod+8")
	app.WaitFor("id:home-dispatch-input", 10*time.Second)

	app.Press("id:home-host")
	app.WaitFor("id:home-host-automatic", 10*time.Second)
	app.Press("id:home-host-automatic")
	app.WaitFor("id:home-host-face >> text:Automatic", 3*time.Second)
	if !app.Find("id:home-worktree").Props.Checked {
		t.Error("an automatic task has no worktree of its own")
	}
	app.Press("id:home-config")
	app.Press("id:home-provider-demo")
	app.Type("id:home-dispatch-input", "Say hello")
	app.Settle()
	app.Screenshot("placement/home")
	app.Focus("id:home-dispatch-input")
	app.Key("enter")
	app.WaitFor("text:Started on Build Server", 20*time.Second)
	if !app.Exists("id:home-dispatch-input") {
		t.Error("the app left the computer that places the tasks")
	}
	app.Screenshot("placement/started")
	if list, err := fixture.DialTestDaemon(t, build).ListWorkspaces(ctx, true); err != nil || len(list) != 1 || list[0].Kind != protocol.WorkspaceKindWorktree {
		t.Errorf("the build server has %+v, %v", list, err)
	}
	if list, err := cl.ListWorkspaces(ctx, true); err != nil || len(list) != 0 {
		t.Errorf("the laptop has %d workspaces, %v", len(list), err)
	}

	// A task that works in the folder itself stays here, and so does one whose computer was chosen.
	app.Press("id:home-worktree")
	app.WaitForGone("id:home-host-face >> text:Automatic", 3*time.Second)
	app.Press("id:home-worktree")
	app.WaitFor("id:home-host-face >> text:Automatic", 3*time.Second)

	app.Press("id:nav-settings")
	app.WaitFor("id:screen-settings", 5*time.Second)
	fixture.SelectSettingsSection(app, "hosts")
	says := func(id, want string) {
		t.Helper()
		app.WaitUntil(15*time.Second, func() bool {
			app.Advance(time.Second)
			return app.Exists("id:"+id) && app.Find("id:"+id).Text == want
		})
	}
	says("settings-node-"+link.ID+"-placement-state", "Next task goes here")
	app.WaitFor("text:No automatic tasks: no CPU left below 80%", 10*time.Second)
	app.WaitFor("id:settings-node-"+link.ID+"-placement >> text:0 of 8 sessions", 5*time.Second)
	app.WaitFor("id:settings-node-"+link.ID+"-placement >> text:Room for ", 5*time.Second)
	app.Settle()
	app.Screenshot("placement/hosts")

	fixture.SelectSettingsSection(app, "daemon")
	app.WaitFor("id:settings-placement-sessions", 5*time.Second)
	app.ScrollIntoView("id:settings-placement-disk")
	app.Press("id:settings-placement-sessions")
	app.Press("id:settings-placement-sessions-2")
	app.WaitUntil(5*time.Second, func() bool {
		cfg, err := cl.GetDaemonConfig(ctx)
		return err == nil && cfg.Placement.MaxSessions == 2 && !cfg.Placement.Disabled
	})
	list := func(id, text string, saved func(protocol.PlacementConfig) bool) {
		t.Helper()
		app.ScrollIntoView("id:" + id)
		app.Focus("id:" + id)
		app.Clear("id:" + id)
		app.Type("id:"+id, text)
		app.Key("enter")
		app.WaitUntil(5*time.Second, func() bool {
			cfg, err := cl.GetDaemonConfig(ctx)
			return err == nil && saved(cfg.Placement) && cfg.Placement.MaxSessions == 2
		})
	}
	list("settings-placement-labels", "zone=home, gpu=yes", func(c protocol.PlacementConfig) bool {
		return protocol.FormatHostLabels(c.Labels) == "gpu=yes,zone=home"
	})
	list("settings-placement-taints", "ci, team=web", func(c protocol.PlacementConfig) bool { return slices.Equal(c.Taints, []string{"ci", "team=web"}) })
	app.WaitUntil(5*time.Second, func() bool { return app.Find("id:settings-placement-labels").Text == "gpu=yes,zone=home" })
	app.Settle()
	app.Screenshot("placement/limits")
	// A list that cannot be read stays in the field and changes nothing.
	app.Focus("id:settings-placement-taints")
	app.Clear("id:settings-placement-taints")
	app.Type("id:settings-placement-taints", "not a taint")
	app.Key("enter")
	app.Settle()
	if got := app.Find("id:settings-placement-taints").Text; got != "not a taint" {
		t.Errorf("the refused taints read %q", got)
	}
	if cfg, err := cl.GetDaemonConfig(ctx); err != nil || !slices.Equal(cfg.Placement.Taints, []string{"ci", "team=web"}) {
		t.Errorf("refused taints were saved: %v, %v", cfg.Placement.Taints, err)
	}
	list("settings-placement-taints", "", func(c protocol.PlacementConfig) bool { return len(c.Taints) == 0 && len(c.Labels) == 2 })
	app.Press("id:settings-placement-accept")
	app.WaitUntil(5*time.Second, func() bool {
		cfg, err := cl.GetDaemonConfig(ctx)
		return err == nil && cfg.Placement.Disabled && !app.Enabled("id:settings-placement-sessions")
	})
}

// PhoneUsageOfEveryComputer reads what two computers used from a phone: together at first, then of the other one alone, and what runs there, which the phone ends.
func PhoneUsageOfEveryComputer(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	t.Cleanup(cancel)
	laptop, build, cl, link := startShops(ctx, t, 5, 40)
	t.Setenv("CODEX_HOME", t.TempDir())
	remote := fixture.DialTestDaemon(t, build)
	turn := func(cl *client.Client) {
		t.Helper()
		a, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}, Prompt: "Say hello"})
		if err != nil {
			t.Fatal(err)
		}
		for {
			snap, err := cl.GetSession(ctx, a.ID)
			if err != nil {
				t.Fatal(err)
			}
			if snap.Status == protocol.SessionStatusIdle && snap.Usage != nil {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	turn(cl)
	turn(remote)
	turn(remote)
	ws, err := remote.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), Title: "Nightly build"})
	if err != nil {
		t.Fatal(err)
	}
	term, err := remote.CreateTerminal(ctx, protocol.CreateTerminalRequest{WorkspaceID: ws.Workspace.ID, Title: "watcher"})
	if err != nil {
		t.Fatal(err)
	}
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: laptop.WSURL(), SkipFirstRun: true})
		return fixture.Phone.Of(cx, st)
	}, nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone), fixture.EnglishStorage(nil))
	app.WaitUntil(20*time.Second, func() bool {
		app.Advance(time.Second)
		return app.Exists("id:tab-bar") && fixture.ReadState(app, st.OnlineComputers) == 2
	})
	shows := func(text string) {
		t.Helper()
		app.WaitFor(`id:usage-history-totals >> text:"`+text+`"`, 20*time.Second)
	}
	app.Post(func() { st.UsageOpen.Set(true) })
	app.WaitFor("id:usage-host-all", 10*time.Second)
	app.WaitFor("id:usage-card-demo", 20*time.Second)
	app.WaitFor(`id:usage-totals >> text:"3"`, 20*time.Second)
	app.WaitFor("id:usage-card-claude >> text:Not signed in on any computer", 20*time.Second)
	app.Settle()
	app.Screenshot("fleet-usage/quotas")
	app.Press("id:usage-tab-history")
	shows("3")
	app.Settle()
	app.Screenshot("fleet-usage/history")
	app.Press("id:usage-host-" + link.ID)
	shows("2")
	app.Press("id:usage-host-here")
	shows("1")
	app.Press("id:usage-host-all")
	app.Press("id:usage-tab-resources")
	app.WaitFor("id:usage-machine-"+link.ID+" >> text:/CPU 40%/", 20*time.Second)
	app.WaitFor("id:usage-machine-here >> text:/CPU 5%/", 20*time.Second)
	app.Settle()
	app.Screenshot("fleet-usage/machines")
	app.Press("id:usage-machine-" + link.ID)
	app.WaitFor("id:usage-resource-row-"+term.ID, 20*time.Second)
	app.Settle()
	app.Screenshot("fleet-usage/resources")
	app.Press("id:usage-resource-end-" + term.ID)
	app.WaitFor("id:resource-end-dialog", 5*time.Second)
	app.Press("id:resource-end-confirm")
	app.WaitForGone("id:usage-resource-row-"+term.ID, 30*time.Second)
	if terms, err := remote.ListTerminals(ctx, ws.Workspace.ID); err != nil || len(terms) != 0 {
		t.Errorf("the build server still has %d terminals, %v", len(terms), err)
	}
	app.Press("id:btn-mobile-back")
	app.WaitForGone("id:usage-modal", 5*time.Second)
	if host := fixture.ReadState(app, st.Resources.Fleet.Host.Get); host != "" {
		t.Errorf("the closed page is still about %q", host)
	}
}

// DesktopClusterFleetAndUsage runs two linked daemons behind the desktop app and verifies that Fleet shows workspaces and KPIs from both computers, and that desktop Usage defaults to all computers, sums quotas and history across both, filters by computer, shows both machines on Resources, and ends a terminal on the remote host.
func DesktopClusterFleetAndUsage(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	t.Cleanup(cancel)
	laptop, build, cl, link := startShops(ctx, t, 5, 40)
	t.Setenv("CODEX_HOME", t.TempDir())
	remote := fixture.DialTestDaemon(t, build)
	turn := func(cl *client.Client) {
		t.Helper()
		a, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}, Prompt: "Say hello"})
		if err != nil {
			t.Fatal(err)
		}
		for {
			snap, err := cl.GetSession(ctx, a.ID)
			if err != nil {
				t.Fatal(err)
			}
			if snap.Status == protocol.SessionStatusIdle && snap.Usage != nil {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	turn(cl)
	turn(remote)
	turn(remote)
	localWS, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), Title: "Local Bench"})
	if err != nil {
		t.Fatal(err)
	}
	remoteWS, err := remote.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), Title: "Nightly build"})
	if err != nil {
		t.Fatal(err)
	}
	term, err := remote.CreateTerminal(ctx, protocol.CreateTerminalRequest{WorkspaceID: remoteWS.Workspace.ID, Title: "watcher"})
	if err != nil {
		t.Fatal(err)
	}

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return fixture.Root(cx, state.BootOptions{DaemonURL: laptop.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
	}, nsgotest.Size(1280, 860), nsgotest.Idiom(core.IdiomDesktop), fixture.EnglishStorage(nil))
	app.WaitUntil(20*time.Second, func() bool {
		app.Advance(time.Second)
		return app.Exists("id:nav-fleet")
	})

	// Fleet shows workspaces from both computers, with the remote host badge.
	app.Press("id:nav-fleet")
	app.WaitFor("id:screen-fleet", 10*time.Second)
	remoteLane := "id:fleet-lane-" + state.RemoteHostKey(link.ID, remoteWS.Workspace.ID)
	app.WaitUntil(25*time.Second, func() bool {
		app.Advance(time.Second)
		return app.Exists("id:fleet-lane-"+localWS.Workspace.ID) && app.Exists(remoteLane)
	})
	app.WaitFor(remoteLane+" >> text:Build Server", 10*time.Second)

	// Desktop Usage opens on All computers, summing both daemons, and can filter per computer and manage remote resources.
	fixture.OpenUsage(app)
	app.WaitFor("id:usage-host-select", 10*time.Second)
	app.WaitFor("id:usage-card-demo", 20*time.Second)
	app.WaitFor("id:usage-card-claude >> text:Not signed in on any computer", 20*time.Second)
	shows := func(text string) {
		t.Helper()
		app.WaitFor(`id:usage-history-turns >> text:"`+text+`"`, 20*time.Second)
	}
	app.Press("id:usage-tab-history")
	shows("3")
	app.Press("id:usage-host-select")
	app.WaitFor("id:usage-host-"+link.ID, 5*time.Second)
	app.Press("id:usage-host-" + link.ID)
	shows("2")
	app.Press("id:usage-host-select")
	app.WaitFor("id:usage-host-here", 5*time.Second)
	app.Press("id:usage-host-here")
	shows("1")
	app.Press("id:usage-host-select")
	app.WaitFor("id:usage-host-all", 5*time.Second)
	app.Press("id:usage-host-all")
	shows("3")

	app.Press("id:usage-tab-resources")
	app.WaitFor("id:usage-machine-"+link.ID+" >> text:/CPU 40%/", 20*time.Second)
	app.WaitFor("id:usage-machine-here >> text:/CPU 5%/", 20*time.Second)
	app.Press("id:usage-machine-" + link.ID)
	app.WaitFor("id:usage-resource-row-"+term.ID, 20*time.Second)
	app.Press("id:usage-resource-end-" + term.ID)
	app.WaitFor("id:resource-end-dialog", 5*time.Second)
	app.Press("id:resource-end-confirm")
	app.WaitForGone("id:usage-resource-row-"+term.ID, 30*time.Second)
	if terms, err := remote.ListTerminals(ctx, remoteWS.Workspace.ID); err != nil || len(terms) != 0 {
		t.Errorf("the build server still has %d terminals, %v", len(terms), err)
	}
}
