//go:build !js

package mobile

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	mobileui "github.com/yldm-ai/kaji/apps/kaji/internal/ui/mobile"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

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
		return mobileui.Root{App: st}
	}, nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone), fixture.EnglishStorage(nil))
	app.WaitUntil(20*time.Second, func() bool { return app.Exists("id:control-sessions") && app.Enabled("id:compose-key") })
	app.Press("id:control-sessions")
	app.WaitFor("id:sessions-page", 5*time.Second)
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
}
