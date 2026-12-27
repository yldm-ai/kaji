//go:build !js

package automation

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

// AlertsWhereThePersonLooks has one workflow wait for an approval and another fail while nobody watches: Home and the phone's Control list show both without a workspace, and the failure goes once it was seen.
func AlertsWhereThePersonLooks(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	dir := t.TempDir()
	run := func(yaml string) protocol.WorkflowRun {
		t.Helper()
		wf, err := cl.SaveWorkflow(ctx, protocol.WorkflowSpec{YAMLSource: yaml})
		if err != nil {
			t.Fatal(err)
		}
		r, err := cl.RunWorkflow(ctx, wf.ID, dir, nil)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	waits := run("id: release\nname: Release\nsteps:\n  - id: ask\n    kind: gate\n    prompt: Ship 1.4.0?\n")
	run("id: nightly\nname: Nightly check\nsteps:\n  - id: work\n    kind: shell\n    command: exit 3\n")

	approval, failure := "workflow:release:"+waits.ID, "workflow:nightly"
	desktop := fixture.StartShellTestAppOn(t, d, state.BootOptions{SkipFirstRun: true}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop))
	desktop.WaitFor("id:home-surface", 5*time.Second)
	desktop.WaitFor("id:home-alert-"+approval, 10*time.Second)
	desktop.WaitFor("id:home-alert-"+failure, 10*time.Second)
	desktop.WaitFor("text:Ship 1.4.0?", 3*time.Second)
	if desktop.Exists("id:home-all-clear") {
		t.Error("Home says that nothing needs the user")
	}
	desktop.Screenshot("home-automation-alerts")

	phone := fixture.StartShellTestAppOn(t, d, state.BootOptions{SkipFirstRun: true}, nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone))
	phone.WaitFor("id:control-alert-"+approval, 10*time.Second)
	phone.WaitFor("id:control-alert-"+failure, 10*time.Second)
	phone.Screenshot("control-automation-alerts")
	phone.Press("id:control-alert-done-" + failure)
	phone.WaitForGone("id:control-alert-"+failure, 5*time.Second)

	desktop.WaitForGone("id:home-alert-"+failure, 5*time.Second)
	desktop.Press("id:home-alert-open-" + approval)
	desktop.WaitFor("id:workflow-gate-card", 5*time.Second)
	if err := cl.ResolveWorkflowGate(ctx, waits.ID, "Approve"); err != nil {
		t.Fatal(err)
	}
	phone.WaitForGone("id:control-alert-"+approval, 5*time.Second)
}
