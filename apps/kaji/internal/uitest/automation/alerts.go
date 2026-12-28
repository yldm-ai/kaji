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

	phone := fixture.StartPhoneTestAppOn(t, d, state.BootOptions{SkipFirstRun: true})
	fixture.PressMobileTab(phone, "tab-control")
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

// AlertsOfEveryComputer has automations fail and wait on three computers, one of which then goes away: Home and the phone's Control list show those of all of them with the computer's name, keep up with the ones they reach, and open and tick them off where they belong.
func AlertsOfEveryComputer(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	start := func() (*server.Daemon, *client.Client) {
		t.Helper()
		d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { d.Close() })
		return d, fixture.DialTestDaemon(t, d)
	}
	dir := t.TempDir()
	run := func(cl *client.Client, yaml string) protocol.WorkflowRun {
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
	fails := func(id, name string) string {
		return "id: " + id + "\nname: " + name + "\nsteps:\n  - id: work\n    kind: shell\n    command: exit 3\n"
	}
	laptop, laptopCli := start()
	build, buildCli := start()
	attic, atticCli := start()
	buildHost, err := laptopCli.AddHubHost(ctx, protocol.ConnectedHost{Name: "Build Server", URL: build.WSURL()})
	if err != nil {
		t.Fatal(err)
	}
	atticHost, err := laptopCli.AddHubHost(ctx, protocol.ConnectedHost{Name: "Attic", URL: attic.WSURL()})
	if err != nil {
		t.Fatal(err)
	}
	run(laptopCli, fails("nightly", "Nightly check"))
	run(buildCli, fails("backup", "Backup"))
	waits := run(buildCli, "id: release\nname: Release\nsteps:\n  - id: ask\n    kind: gate\n    prompt: Ship 1.4.0?\n")
	run(atticCli, fails("sync", "Photo sync"))
	local, failed := "workflow:nightly", buildHost.ID+":workflow:backup"
	approval, away := buildHost.ID+":workflow:release:"+waits.ID, atticHost.ID+":workflow:sync"

	desktop := fixture.StartShellTestAppOn(t, laptop, state.BootOptions{SkipFirstRun: true}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop))
	phone := fixture.StartShellTestAppOn(t, laptop, state.BootOptions{SkipFirstRun: true}, nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone))
	fixture.PressMobileTab(phone, "tab-control")
	for _, key := range []string{local, failed, approval, away} {
		desktop.WaitFor("id:home-alert-"+key, 20*time.Second)
		phone.WaitFor("id:control-alert-"+key, 20*time.Second)
	}
	desktop.WaitFor("id:home-alert-host-"+approval+" >> text:Build Server", 3*time.Second)
	desktop.WaitFor("id:home-alert-host-"+away+" >> text:Attic", 3*time.Second)
	phone.WaitFor("id:control-alert-"+approval+" >> text:/Build Server/", 3*time.Second)
	desktop.Screenshot("home-alerts-of-every-computer")
	phone.Screenshot("control-alerts-of-every-computer")

	// The attic goes away. Its row stays without its actions, and the others go on.
	attic.Close()
	desktop.WaitUntil(30*time.Second, func() bool { return desktop.Find("id:home-alert-open-" + away).Props.Disabled })
	phone.WaitForGone("id:control-alert-open-"+away, 30*time.Second)
	run(buildCli, fails("deploy", "Deploy"))
	desktop.WaitFor("id:home-alert-"+buildHost.ID+":workflow:deploy", 20*time.Second)

	// A failure is ticked off on the computer it belongs to.
	phone.Press("id:control-alert-done-" + failed)
	phone.WaitForGone("id:control-alert-"+failed, 10*time.Second)
	desktop.WaitForGone("id:home-alert-"+failed, 20*time.Second)
	if alerts, err := buildCli.ListAutomationAlerts(ctx); err != nil || len(alerts) != 2 {
		t.Fatalf("the alerts of the build server = %+v, %v", alerts, err)
	}
	if !desktop.Exists("id:home-alert-" + local) {
		t.Fatal("the failure of the laptop went as well")
	}

	// The approval opens on its computer.
	desktop.Press("id:home-alert-open-" + approval)
	desktop.WaitFor("id:workflow-gate-card", 20*time.Second)
	if err := buildCli.ResolveWorkflowGate(ctx, waits.ID, "Approve"); err != nil {
		t.Fatal(err)
	}
	phone.WaitForGone("id:control-alert-"+approval, 20*time.Second)
}
