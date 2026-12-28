//go:build !js

package hosts

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// startHostGroups starts the app beside two saved computers, one with workspaces and one without, and returns the IDs of the workspaces.
func startHostGroups(t *testing.T, opts ...nsgotest.Option) (*nsgotest.App, *state.AppState, []string) {
	t.Helper()
	local, build, spare := fixture.StartTestDaemon(t), fixture.StartTestDaemon(t), fixture.StartTestDaemon(t)
	var ids []string
	cl := fixture.DialTestDaemon(t, build)
	for _, title := range []string{"Retry failed invoices", "Cursor pagination"} {
		res, err := cl.CreateWorkspace(t.Context(), protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), Title: title})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, res.Workspace.ID)
	}
	saved, err := json.Marshal([]state.HostEntry{{ID: "build", Name: "Build Server", URL: build.WSURL(), Color: "amber"}, {ID: "attic", Name: "Attic", URL: spare.WSURL(), Color: "sky"}})
	if err != nil {
		t.Fatal(err)
	}
	pref, err := json.Marshal(map[string]any{"version": 0, "value": string(saved)})
	if err != nil {
		t.Fatal(err)
	}
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: local.WSURL(), SkipFirstRun: true})
		return fixture.RootOf(cx, st)
	}, append([]nsgotest.Option{fixture.EnglishStorage(map[string]string{"kaji.remoteHosts": string(pref)})}, opts...)...)
	return app, st, ids
}

// HostGroups has each other computer as a group of the sidebar with its workspaces, which folds, and starts a workspace on one from the button beside its name, also on one that has none yet. What was typed for the computer it leaves is there again on the way back.
func HostGroups(t *testing.T) {
	app, st, ids := startHostGroups(t, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop))
	const build, attic = "id:sidebar-host-build", "id:sidebar-host-attic"
	app.WaitFor(build+" >> id:host-ws-row-build-"+ids[0], 15*time.Second)
	app.WaitFor(build+" >> id:host-ws-row-build-"+ids[1], 3*time.Second)
	app.WaitFor(attic, 15*time.Second)
	if app.Find(attic).Frame.Origin.Y >= app.Find(build).Frame.Origin.Y {
		t.Fatal("the computers are not listed by name")
	}
	app.Settle()
	app.Screenshot("host-groups/sidebar")

	app.Press("id:sidebar-host-toggle-build")
	app.WaitForGone("id:host-ws-row-build-"+ids[0], 3*time.Second)
	app.Press("id:sidebar-host-toggle-build")
	app.WaitFor("id:host-ws-row-build-"+ids[0], 3*time.Second)

	// With many computers those the user has not folded or opened show only their name.
	app.Post(func() {
		st.Hosts.Set(append(slices.Clone(st.Hosts.GetUntracked()), state.HostEntry{ID: "lab", Name: "Lab", URL: "ws://127.0.0.1:1/ws"}))
	})
	app.Settle()
	app.WaitFor("id:host-ws-row-build-"+ids[0], 3*time.Second)
	app.Post(func() { _ = st.Shell.CollapsedSections.Set(nil) })
	app.WaitForGone("id:host-ws-row-build-"+ids[0], 3*time.Second)
	app.WaitFor("id:sidebar-host-status-build", 3*time.Second)
	app.Settle()
	app.Screenshot("host-groups/folded")
	app.Press("id:sidebar-host-toggle-build")
	app.WaitFor("id:host-ws-row-build-"+ids[0], 3*time.Second)

	const typed = "Look into the failed invoices"
	app.Post(func() { st.Home.SetDraft(typed) })
	app.Press("id:sidebar-host-new-attic")
	app.WaitFor("id:new-workspace-dialog", 15*time.Second)
	if draft := fixture.ReadState(app, st.Home.Draft); draft != "" {
		t.Fatalf("the task for the other computer came along: %q", draft)
	}
	if host := fixture.ReadState(app, st.ActiveHostID.GetUntracked); host != "attic" {
		t.Fatalf("the dialog starts a workspace on %q", host)
	}
	// The computer that was active is a group of its own now.
	app.WaitFor("id:sidebar-host-local", 15*time.Second)
	app.WaitForGone(attic, 3*time.Second)
	app.Settle()
	app.Screenshot("host-groups/new-workspace")

	app.Key("escape")
	app.WaitForGone("id:new-workspace-dialog", 3*time.Second)
	app.Press("id:sidebar-host-new-local")
	app.WaitFor("id:new-workspace-dialog", 15*time.Second)
	if draft := fixture.ReadState(app, st.Home.Draft); draft != typed {
		t.Fatalf("back on the first computer its task is %q", draft)
	}
}

// HostGroupsPhone is HostGroups on a phone's Spaces page, where the button starts a session.
func HostGroupsPhone(t *testing.T) {
	app, st, ids := startHostGroups(t, nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone))
	fixture.PressMobileTab(app, "tab-spaces")
	app.WaitFor("id:sidebar-host-build >> id:host-ws-row-build-"+ids[0], 15*time.Second)
	app.WaitFor("id:sidebar-host-attic", 15*time.Second)
	app.Settle()
	app.Screenshot("host-groups/phone")

	active := fixture.ReadState(app, st.ActiveHostID.GetUntracked)
	app.Press("id:sidebar-host-toggle-build")
	app.WaitForGone("id:host-ws-row-build-"+ids[0], 3*time.Second)
	app.Press("id:sidebar-host-new-build")
	app.WaitFor("id:compose", 15*time.Second)
	// The page sends to that computer, and the app stays with the one it is connected to.
	app.WaitFor("id:compose-host >> text:Build Server", 15*time.Second)
	if host := fixture.ReadState(app, st.ActiveHostID.GetUntracked); host != active {
		t.Fatalf("the app went from %q to %q", active, host)
	}
}

// LinkedHostsPhone has a phone that is paired with one computer list on its Spaces page also the workspaces of those that only this computer is linked to, count them, and open them. With many computers, one where a session works is open and the others show their name.
func LinkedHostsPhone(t *testing.T) {
	local := fixture.StartTestDaemon(t)
	owner := fixture.DialTestDaemon(t, local)
	create := func(d *server.Daemon, title string, works bool) string {
		req := protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), Title: title}
		if works {
			req.InitialSession, req.InitialPrompt = &protocol.SessionConfig{Provider: "demo", Model: "kaji-fast", Mode: "default"}, "Run shell verification with permission"
		}
		res, err := fixture.DialTestDaemon(t, d).CreateWorkspace(t.Context(), req)
		if err != nil {
			t.Fatal(err)
		}
		return res.Workspace.ID
	}
	create(local, "Fix the login", false)
	links, workspaces := map[string]string{}, map[string]string{}
	for _, name := range []string{"Node", "Attic", "Studio"} {
		d := fixture.StartTestDaemon(t)
		workspaces[name] = create(d, "Work on "+name, name == "Node")
		h, err := owner.AddHubHost(t.Context(), protocol.ConnectedHost{Name: name, URL: d.WSURL()})
		if err != nil {
			t.Fatal(err)
		}
		links[name] = h.ID
	}
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: local.WSURL(), SkipFirstRun: true})
		return fixture.RootOf(cx, st)
	}, fixture.EnglishStorage(nil), nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone))
	row := func(name string) string { return "id:host-ws-row-" + links[name] + "-" + workspaces[name] }
	fixture.PressMobileTab(app, "tab-spaces")
	for name := range links {
		app.WaitFor("id:sidebar-host-"+links[name], 15*time.Second)
	}
	app.WaitFor(row("Node"), 15*time.Second)
	app.WaitFor("id:spaces-view-all >> text:4", 5*time.Second)
	if app.Exists(row("Attic")) || app.Exists(row("Studio")) {
		t.Error("a computer where nothing goes on is open among many")
	}
	app.Settle()
	app.Screenshot("host-groups/phone-linked")

	app.Press("id:sidebar-host-toggle-" + links["Node"])
	app.WaitForGone(row("Node"), 3*time.Second)
	app.Press("id:sidebar-host-toggle-" + links["Studio"])
	app.WaitFor(row("Studio"), 3*time.Second)
	app.Settle()
	app.Press(row("Studio"))
	app.WaitUntil(20*time.Second, func() bool {
		return fixture.ReadState(app, st.ActiveHostID.GetUntracked) == links["Studio"] && fixture.ReadState(app, st.SelectedWorkspaceID.GetUntracked) == workspaces["Studio"]
	})
	if saved := fixture.ReadState(app, st.Hosts.GetUntracked); slices.ContainsFunc(saved, func(h state.HostEntry) bool { return h.ID == links["Studio"] }) {
		t.Error("the linked computer was saved")
	}
}

// LinkedHostNewSessionPhone starts a session on a computer that the phone reaches only through the one it is paired with.
func LinkedHostNewSessionPhone(t *testing.T) {
	local, node := fixture.StartTestDaemon(t), fixture.StartTestDaemon(t)
	link, err := fixture.DialTestDaemon(t, local).AddHubHost(t.Context(), protocol.ConnectedHost{Name: "Node", URL: node.WSURL()})
	if err != nil {
		t.Fatal(err)
	}
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: local.WSURL(), SkipFirstRun: true})
		return fixture.RootOf(cx, st)
	}, fixture.EnglishStorage(nil), nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone))
	fixture.PressMobileTab(app, "tab-spaces")
	app.WaitFor("id:sidebar-host-new-"+link.ID, 15*time.Second)
	app.Settle()
	app.Press("id:sidebar-host-new-" + link.ID)
	app.WaitFor("id:compose", 15*time.Second)
	if host := fixture.ReadState(app, st.ActiveHostID.GetUntracked); host != link.ID {
		t.Fatalf("the session starts on %q", host)
	}
}
