//go:build !js

package phone

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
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

// MobileWorkspaceHistory opens a session archived before the phone connected, then opens the workspace files without restoring the session.
func MobileWorkspaceHistory(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	cl := fixture.DialTestDaemon(t, d)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("Notes"), 0600); err != nil {
		t.Fatal(err)
	}
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: dir, Title: "Release notes", InitialSession: &protocol.SessionConfig{Provider: "demo", Model: "kaji-fast", Mode: "default"}, InitialPrompt: "Review the release notes"})
	if err != nil || res.Session == nil {
		t.Fatalf("create: %v", err)
	}
	id := res.Session.ID
	if _, err := cl.WaitForFinish(ctx, id, 20000); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.ArchiveSession(ctx, id, true); err != nil {
		t.Fatal(err)
	}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return fixture.Phone.Boot(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
	}, nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone), fixture.EnglishStorage(nil))
	app.WaitFor("id:team-surface", 10*time.Second)
	fixture.PressMobileTab(app, "tab-spaces")
	button := "id:ws-history-" + res.Workspace.ID
	app.WaitFor(button, 10*time.Second)
	app.Press(button)
	app.WaitFor("id:sessions-row-"+id, 10*time.Second)
	app.Press("id:sessions-row-" + id)
	app.WaitFor("id:session-archived", 10*time.Second)
	app.WaitFor("id:user-message >> text:Review the release notes", 10*time.Second)
	app.WaitFor("id:assistant-message >> text:Received prompt: Review the release notes", 10*time.Second)
	if snap, err := cl.GetSession(ctx, id); err != nil || !snap.Archived {
		t.Fatalf("archived=%v err=%v", snap.Archived, err)
	}
	fixture.ExpireToasts(app)
	app.Back()
	app.WaitFor("id:workspace-files", 5*time.Second)
	app.Press("id:workspace-files")
	app.WaitFor("id:explorer-entry-README.md", 10*time.Second)
}

// MobileSessions lists the sessions of every computer on a phone whose own computer is not the control center: the center it links to tells of one more, which only the center reaches. An archived session is listed, the ID of one is copied, and one of each computer opens and leads back to the list.
func MobileSessions(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	start := func(config string) (*server.Daemon, *client.Client) {
		home := t.TempDir()
		if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte(config), 0o600); err != nil {
			t.Fatal(err)
		}
		d, err := server.Start(server.Options{HomeDir: home, ListenAddr: "127.0.0.1:0"})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { d.Close() })
		return d, fixture.DialTestDaemon(t, d)
	}
	talk := func(cl *client.Client, title string) string {
		t.Helper()
		res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), Title: title, InitialSession: &protocol.SessionConfig{Provider: "demo", Model: "kaji-fast", Mode: "default"}, InitialPrompt: "hello"})
		if err != nil || res.Session == nil {
			t.Fatalf("create %s: %v", title, err)
		}
		if _, err := cl.WaitForFinish(ctx, res.Session.ID, 20000); err != nil {
			t.Fatal(err)
		}
		return res.Session.ID
	}
	entry, entryCl := start("")
	center, centerCl := start("control_center:\n  enabled: true\n")
	far, farCl := start("")
	own, put, there, beyond := talk(entryCl, "Own work"), talk(entryCl, "Put away"), talk(centerCl, "Center work"), talk(farCl, "Far work")
	if _, err := entryCl.ArchiveSession(ctx, put, true); err != nil {
		t.Fatal(err)
	}
	if _, err := centerCl.AddHubHost(ctx, protocol.ConnectedHost{Name: "Build Server", URL: far.WSURL()}); err != nil {
		t.Fatal(err)
	}
	if _, err := entryCl.AddHubHost(ctx, protocol.ConnectedHost{Name: "Studio", URL: center.WSURL()}); err != nil {
		t.Fatal(err)
	}

	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: entry.WSURL(), SkipFirstRun: true})
		return fixture.Phone.Of(cx, st)
	}, nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone), fixture.EnglishStorage(nil))
	app.WaitFor("id:team-surface", 10*time.Second)
	fixture.PressMobileTab(app, "tab-control")
	app.WaitUntil(20*time.Second, func() bool { return app.Exists("id:control-sessions") && app.Enabled("id:compose-key") })
	app.Press("id:control-sessions")
	app.WaitFor("id:sessions-page", 5*time.Second)
	// All four are done or put away, which the page does not show at first.
	app.WaitFor("id:sessions-nothing", 5*time.Second)
	app.Press("id:sessions-chips-all")
	app.WaitUntil(30*time.Second, func() bool {
		app.Advance(5 * time.Second)
		return app.Exists("id:sessions-row-"+own) && app.Exists("id:sessions-row-"+put) && app.Exists("id:sessions-row-"+there) && app.Exists("id:sessions-row-"+beyond)
	})
	if label := app.Find("id:sessions-chips-all").Props.Label; label != "All, 4" {
		t.Fatalf("All is labelled %q", label)
	}
	for id, want := range map[string]string{put: "Archived", there: "Studio", beyond: "Build Server"} {
		// A computer's session can be listed a moment before the name that this phone's computer gives it.
		var label string
		app.WaitUntil(5*time.Second, func() bool {
			label = app.Find("id:sessions-row-" + id).Props.Label
			return strings.Contains(label, want)
		})
		if !strings.Contains(label, want) {
			t.Fatalf("the row of %s says %q, want %s", id, label, want)
		}
	}
	app.Settle()
	app.Screenshot("mobile/after-sessions")
	app.Press("id:sessions-copy-" + beyond)
	app.WaitUntil(3*time.Second, func() bool { return app.Clipboard == beyond })

	// The phone has no way of its own to the far computer: its own computer passes on to the center, which reaches it.
	fixture.ExpireToasts(app)
	app.Press("id:sessions-row-" + beyond)
	fixture.WaitState(t, app, 20*time.Second, func() bool { return st.SelectedSessionID.GetUntracked() == beyond })
	app.WaitFor("id:mobile-workspace-header", 10*time.Second)
	fixture.ExpireToasts(app)
	app.Back()
	app.WaitFor("id:sessions-page", 5*time.Second)

	app.Press("id:sessions-row-" + own)
	fixture.WaitState(t, app, 20*time.Second, func() bool { return st.SelectedSessionID.GetUntracked() == own })
	app.WaitFor("id:mobile-workspace-header", 10*time.Second)
	fixture.ExpireToasts(app)
	app.Back()
	app.WaitFor("id:sessions-page", 5*time.Second)
	app.WaitUntil(20*time.Second, func() bool { return app.Exists("id:sessions-row-" + there) })
	app.Press("id:sessions-row-" + there)
	fixture.WaitState(t, app, 20*time.Second, func() bool { return st.SelectedSessionID.GetUntracked() == there })
	app.WaitFor("id:mobile-workspace-header", 10*time.Second)
	fixture.ExpireToasts(app)

	// The filter lasted while the user went to and fro. Opened anew, the page starts with what goes on.
	app.Back()
	app.WaitFor("id:sessions-row-"+own, 20*time.Second)
	app.Back()
	app.WaitFor("id:control-sessions", 5*time.Second)
	app.Settle()
	app.Press("id:control-sessions")
	app.WaitFor("id:sessions-nothing", 5*time.Second)
}

// MobileSessionNavigationNoReconnect verifies that tapping into a session detail and returning to the session list on a paired phone never flashes offline or reconnects, and that switching to an online linked fleet host stays calm without showing the offline bar.
func MobileSessionNavigationNoReconnect(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	t.Setenv("KAJI_METADATA_GENERATION", "manual")
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	startFleet := func() (*server.Daemon, *client.Client) {
		t.Helper()
		var self atomic.Value
		self.Store("")
		d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", Fleet: &server.FleetOptions{
			SelfAddresses: func(protocol.ConnectedHost) []string { return []string{self.Load().(string)} },
			ShareAddress:  func(h protocol.ConnectedHost) string { return h.URL },
			SelfEntry:     func() string { return self.Load().(string) },
		}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { d.Close() })
		self.Store(d.WSURL())
		return d, fixture.DialTestDaemon(t, d)
	}
	talk := func(cl *client.Client, title string) (wsID, sessionID string) {
		t.Helper()
		res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), Title: title, InitialSession: &protocol.SessionConfig{Provider: "demo", Model: "kaji-fast", Mode: "default"}, InitialPrompt: "hello"})
		if err != nil || res.Session == nil {
			t.Fatalf("create %s: %v", title, err)
		}
		if _, err := cl.WaitForFinish(ctx, res.Session.ID, 20000); err != nil {
			t.Fatal(err)
		}
		return res.Workspace.ID, res.Session.ID
	}

	entry, entryCl := startFleet()
	studio, studioCl := startFleet()
	ownWS, ownSess := talk(entryCl, "Local build")
	_, remoteSess := talk(studioCl, "Remote review")
	if _, err := entryCl.AddHubHost(ctx, protocol.ConnectedHost{Name: "Studio", URL: studio.WSURL()}); err != nil {
		t.Fatal(err)
	}
	inv, err := entry.CreateInvitation(protocol.CreateInvitationRequest{Preset: protocol.PresetOperator})
	if err != nil {
		t.Fatal(err)
	}

	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{SkipFirstRun: true})
		return fixture.Phone.Of(cx, st)
	}, nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone), nsgotest.Secrets(map[string]string{}), fixture.EnglishStorage(nil))

	app.Post(func() { _ = st.AddHostFromPairing(inv.Link, "Laptop") })
	fixture.WaitState(t, app, 20*time.Second, func() bool {
		if st.ConnStatus.GetUntracked() != "connected" {
			return false
		}
		hosts := st.Hosts.GetUntracked()
		if len(hosts) != 1 || hosts[0].Token == "" || strings.HasPrefix(hosts[0].Token, protocol.InvitationTokenPrefix) {
			return false
		}
		if len(st.Workspaces.GetUntracked()) == 0 || len(st.Sessions.GetUntracked()) == 0 {
			return false
		}
		for _, h := range st.HubHosts.GetUntracked() {
			if h.ServerID == studio.ServerID() && h.Status == "online" {
				return true
			}
		}
		return false
	})
	// Wait until the linked Studio daemon learns the paired phone's principal.
	deadline := time.Now().Add(20 * time.Second)
	for {
		known, err := studioCl.ListPrincipals(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(known) > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("linked daemon never learned paired phone principal")
		}
		time.Sleep(20 * time.Millisecond)
	}

	app.WaitFor("id:team-surface", 10*time.Second)
	fixture.PressMobileTab(app, "tab-control")
	app.WaitFor("id:control-room-surface", 10*time.Second)
	app.WaitFor("id:control-chips-all", 10*time.Second)
	app.Press("id:control-chips-all")
	app.WaitFor("id:control-row-workspace:"+ownWS, 10*time.Second)
	// The session of the other computer may still move the row, which takes no tap for a moment then.
	app.WaitFor("id:control-list >> text:Remote review", 20*time.Second)
	app.Advance(state.CardGuard)

	var flashed, unreachable, lostSet atomic.Bool
	app.Post(func() {
		st.Scope.Effect(func() {
			if st.ShownStatus() != "connected" {
				flashed.Store(true)
			}
			if st.Unreachable() {
				unreachable.Store(true)
			}
			if !st.LostAt.Get().IsZero() {
				lostSet.Store(true)
			}
		})
	})
	app.Settle()

	firstClient, firstGen := st.Client(), st.ConnGen.GetUntracked()
	app.Screenshot("mobile/session-nav-list")

	// Same-host Activity -> Session detail -> Back must keep the live connection with zero offline bar.
	app.Press("id:control-row-workspace:" + ownWS)
	fixture.WaitState(t, app, 10*time.Second, func() bool { return st.SelectedSessionID.GetUntracked() == ownSess })
	app.WaitFor("id:mobile-workspace-header", 10*time.Second)
	app.Settle()
	app.Screenshot("mobile/session-nav-detail")
	if st.Client() != firstClient || st.ConnGen.GetUntracked() != firstGen || st.ConnStatus.GetUntracked() != "connected" {
		t.Fatalf("tapping session detail reconnected: sameClient=%v gen=%d (want %d) status=%q", st.Client() == firstClient, st.ConnGen.GetUntracked(), firstGen, st.ConnStatus.GetUntracked())
	}
	if app.Exists("id:phone-offline") {
		t.Fatal("offline bar appeared on session detail")
	}

	fixture.ExpireToasts(app)
	app.Back()
	app.WaitFor("id:control-room-surface", 10*time.Second)
	app.Settle()
	app.Screenshot("mobile/session-nav-returned")
	if st.Client() != firstClient || st.ConnGen.GetUntracked() != firstGen || st.ConnStatus.GetUntracked() != "connected" {
		t.Fatalf("returning to session list reconnected: sameClient=%v gen=%d (want %d) status=%q", st.Client() == firstClient, st.ConnGen.GetUntracked(), firstGen, st.ConnStatus.GetUntracked())
	}
	if app.Exists("id:phone-offline") {
		t.Fatal("offline bar appeared after returning to session list")
	}

	// Same-host All Sessions -> Session detail -> Back must also keep the live connection.
	app.Press("id:control-sessions")
	app.WaitFor("id:sessions-page", 5*time.Second)
	app.Press("id:sessions-chips-all")
	app.WaitUntil(30*time.Second, func() bool {
		app.Advance(5 * time.Second)
		return app.Exists("id:sessions-row-"+ownSess) && app.Exists("id:sessions-row-"+remoteSess)
	})
	app.Press("id:sessions-row-" + ownSess)
	fixture.WaitState(t, app, 10*time.Second, func() bool { return st.SelectedSessionID.GetUntracked() == ownSess })
	app.WaitFor("id:mobile-workspace-header", 10*time.Second)
	if st.Client() != firstClient || st.ConnGen.GetUntracked() != firstGen || app.Exists("id:phone-offline") {
		t.Fatalf("opening own session from All Sessions reconnected or showed offline: sameClient=%v gen=%d (want %d) offline=%v", st.Client() == firstClient, st.ConnGen.GetUntracked(), firstGen, app.Exists("id:phone-offline"))
	}
	fixture.ExpireToasts(app)
	app.Back()
	app.WaitFor("id:sessions-page", 5*time.Second)
	if st.Client() != firstClient || st.ConnGen.GetUntracked() != firstGen || app.Exists("id:phone-offline") {
		t.Fatalf("returning to All Sessions reconnected or showed offline: sameClient=%v gen=%d (want %d) offline=%v", st.Client() == firstClient, st.ConnGen.GetUntracked(), firstGen, app.Exists("id:phone-offline"))
	}

	// Cross-host fleet session detail -> Back stays calm (no offline bar) and returning to All Sessions keeps the remote connection.
	app.Press("id:sessions-row-" + remoteSess)
	fixture.WaitState(t, app, 20*time.Second, func() bool {
		return st.ConnStatus.GetUntracked() == "connected" && st.ServerInfo.GetUntracked().ServerID == studio.ServerID() && st.SelectedSessionID.GetUntracked() == remoteSess
	})
	app.WaitFor("id:mobile-workspace-header", 10*time.Second)
	app.Settle()
	app.Screenshot("mobile/session-nav-remote-detail")
	if app.Exists("id:phone-offline") {
		t.Fatal("offline bar appeared on remote fleet session detail")
	}

	remoteClient, remoteGen := st.Client(), st.ConnGen.GetUntracked()
	fixture.ExpireToasts(app)
	app.Back()
	app.WaitFor("id:sessions-page", 5*time.Second)
	app.Settle()
	app.Screenshot("mobile/session-nav-remote-returned")
	if st.Client() != remoteClient || st.ConnGen.GetUntracked() != remoteGen || st.ConnStatus.GetUntracked() != "connected" {
		t.Fatalf("returning from remote session detail reconnected: sameClient=%v gen=%d (want %d) status=%q", st.Client() == remoteClient, st.ConnGen.GetUntracked(), remoteGen, st.ConnStatus.GetUntracked())
	}
	if app.Exists("id:phone-offline") {
		t.Fatal("offline bar appeared after returning from remote session detail")
	}

	if flashed.Load() || unreachable.Load() || lostSet.Load() {
		t.Fatalf("navigation flashed offline/connecting: shown!=connected=%v unreachable=%v lostSet=%v", flashed.Load(), unreachable.Load(), lostSet.Load())
	}
}
