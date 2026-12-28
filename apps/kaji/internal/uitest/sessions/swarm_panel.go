//go:build !js

package sessions

import (
	"context"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// startSwarm starts a demo swarm of many painters of which two may work at once, so most of its tasks wait, and opens the chat of its lead.
func startSwarm(ctx context.Context, t *testing.T, size core.Size, idiom core.Idiom) (*nsgotest.App, *client.Client, protocol.CreateWorkspaceResponse) {
	t.Helper()
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return fixture.Root(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
	}, nsgotest.Size(size.Width, size.Height), nsgotest.Idiom(idiom), fixture.EnglishStorage(nil))
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cl.Close() })
	cfg, err := cl.GetDaemonConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg.SwarmMaxLoad = 1_000_000 // whatever else this computer does
	cfg.SwarmMaxWorkers = 2
	if _, err := cl.SetDaemonConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), Title: "Sunset", InitialSession: &protocol.SessionConfig{Provider: "demo", Model: "kaji-fast", Mode: "default", Title: "Lead painter"}, InitialPrompt: "Paint a sunset with a swarm"})
	if err != nil {
		t.Fatal(err)
	}
	return app, cl, res
}

// swarmWaits waits until the daemon says why a task of the swarm waits, and returns the swarm.
func swarmWaits(ctx context.Context, t *testing.T, app *nsgotest.App, cl *client.Client) (sw protocol.SwarmInfo) {
	t.Helper()
	app.WaitUntil(30*time.Second, func() bool {
		swarms, err := cl.SwarmStatus(ctx)
		if err != nil || len(swarms) != 1 {
			return false
		}
		sw = swarms[0]
		for _, task := range sw.Tasks {
			if task.Cause == protocol.SwarmWaitLimit {
				return true
			}
		}
		return false
	})
	return sw
}

// swarmEnded checks that the swarm is over, and that its workers rest as after Stop, without an error.
func swarmEnded(ctx context.Context, t *testing.T, app *nsgotest.App, cl *client.Client, workspaceID, leadID string) {
	t.Helper()
	app.WaitUntil(30*time.Second, func() bool {
		swarms, err := cl.SwarmStatus(ctx)
		return err == nil && len(swarms) == 0
	})
	all, err := cl.ListSessions(ctx, workspaceID, true)
	if err != nil {
		t.Fatal(err)
	}
	workers := 0
	for _, a := range all {
		if a.ID == leadID {
			continue
		}
		workers++
		if snap, err := cl.WaitForFinish(ctx, a.ID, 10000); err != nil || snap.Session.LastError != "" {
			t.Errorf("worker %s after the end: %v, %q", a.Title, err, snap.Session.LastError)
		}
	}
	if workers == 0 {
		t.Error("the swarm had no worker")
	}
}

// SwarmPanel follows a swarm from its lead's chat: how far it is, what it used of its budget and why a task waits. A task opens its worker, and the swarm ends as a whole after a question.
func SwarmPanel(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	app, cl, res := startSwarm(ctx, t, core.Size{Width: 1280, Height: 820}, core.IdiomDesktop)
	fixture.RevealRow(app, res.Workspace.ID)
	app.Press("id:ws-row-" + res.Workspace.ID)
	app.WaitFor("id:session-conversation", 5*time.Second)
	sw := swarmWaits(ctx, t, app, cl)
	app.WaitFor("id:track-pill-swarm", 5*time.Second)
	app.Press("id:track-pill-swarm")
	app.WaitFor("id:track-panel-swarm >> id:swarm-"+sw.ID, 3*time.Second)
	app.WaitFor("id:track-panel-swarm >> text:Starts when another worker is done >> nth=0", 5*time.Second)
	app.WaitFor("id:track-panel-swarm >> text:Running >> nth=0", 5*time.Second)
	app.WaitFor("id:track-panel-swarm >> text:/of \\$10\\.00/", 3*time.Second)
	app.Settle()
	app.Screenshot("swarm-panel/01-queue")

	// What the user tells the workers shows in the panel, and those that have not begun get it with their task.
	app.Type("id:swarm-message-text", "Use warm colors")
	app.Press("id:swarm-message-send")
	app.WaitFor("id:swarm-message >> text:Use warm colors", 5*time.Second)
	app.WaitUntil(3*time.Second, func() bool { return app.Find("id:swarm-message-text").Text == "" })
	if swarms, err := cl.SwarmStatus(ctx); err != nil || len(swarms) != 1 || len(swarms[0].Messages) != 1 || len(swarms[0].Messages[0].To) < 3 || swarms[0].Messages[0].From != protocol.SwarmUser {
		t.Fatalf("the message: %+v, %v", swarms, err)
	}
	app.Settle()
	app.Screenshot("swarm-panel/01-message")

	// No question is answered by leaving it.
	app.Press("id:swarm-end")
	app.WaitFor("id:swarm-end-confirm", 3*time.Second)
	app.Settle()
	app.Screenshot("swarm-panel/02-question")
	app.Press("id:swarm-end-dialog >> text:Cancel")
	app.WaitForGone("id:swarm-end-confirm", 3*time.Second)
	if swarms, err := cl.SwarmStatus(ctx); err != nil || len(swarms) != 1 || swarms[0].Budget.Stop != nil {
		t.Fatalf("the swarm after Cancel: %+v, %v", swarms, err)
	}

	app.Press("id:swarm-end")
	app.WaitFor("id:swarm-end-confirm", 3*time.Second)
	app.Press("id:swarm-end-confirm")
	app.WaitForGone("id:track-pill-swarm", 30*time.Second)
	swarmEnded(ctx, t, app, cl, res.Workspace.ID, res.Session.ID)
	app.WaitFor("id:track-pill-subagents", 5*time.Second)
	app.Settle()
	app.Screenshot("swarm-panel/03-ended")
}

// PhoneSwarm does the same on a phone, on the sheet of what goes on beside the turn.
func PhoneSwarm(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	app, cl, res := startSwarm(ctx, t, core.Size{Width: 390, Height: 844}, core.IdiomPhone)
	fixture.PressMobileTab(app, "tab-spaces")
	fixture.RevealRow(app, res.Workspace.ID)
	app.Press("id:ws-row-" + res.Workspace.ID)
	app.WaitFor("id:mobile-workspace-header", 5*time.Second)
	sw := swarmWaits(ctx, t, app, cl)
	app.WaitFor("id:thread-beside >> text:Swarm", 5*time.Second)
	app.Press("id:thread-beside")
	app.WaitFor("id:thread-beside-sheet >> id:swarm-end", 3*time.Second)
	app.WaitFor("id:thread-beside-sheet >> text:Starts when another worker is done >> nth=0", 5*time.Second)
	app.Settle()
	app.Screenshot("swarm-panel/04-phone")
	app.ScrollIntoView("id:swarm-end")
	app.Press("id:swarm-end")
	app.WaitFor("id:swarm-end-confirm", 3*time.Second)
	app.Settle()
	app.Screenshot("swarm-panel/05-phone-question")
	app.Press("id:swarm-end-confirm")
	swarmEnded(ctx, t, app, cl, res.Workspace.ID, res.Session.ID)
	app.WaitForGone("id:swarm-row-"+sw.ID, 5*time.Second)
}
