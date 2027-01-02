//go:build !js

package main

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/desktop/focus"
	"github.com/yldm-ai/kaji/apps/internal/ui/desktop/tools/ops"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fakehost"
	"github.com/yldm-ai/kaji/apps/internal/uitest/focused"
	"github.com/yldm-ai/kaji/apps/ops/internal/shell"
	"github.com/yldm-ai/kaji/packages/protocol"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestFocusedOps(t *testing.T) {
	a := focused.Start(t, shell.Client, "ops", false)
	const wait = 15 * time.Second
	a.WaitFor("id:settings-nodes", wait)
	a.Press("id:ops-refresh")
	a.WaitFor("id:focus-workspace-"+a.Workspace.ID, wait)
	const load = "id:settings-node-local-load-value"
	a.WaitFor(load, wait)
	a.Settle()
	if figure, tile := a.Find(load).WindowFrame(), a.Find("id:settings-node-local-cpu").WindowFrame(); figure.Origin.X < tile.Origin.X || figure.Origin.X+figure.Size.Width > tile.Origin.X+tile.Size.Width {
		t.Fatalf("the load %+v leaves its tile %+v", figure, tile)
	}
	a.Screenshot("ops")
	a.Type("id:focus-search", "unmatched-search")
	a.WaitFor("id:focus-no-workspaces", wait)
	a.Clear("id:focus-search")
	a.Type("id:focus-search", a.Workspace.Cwd)
	a.WaitFor("id:focus-workspace-"+a.Workspace.ID, wait)
	a.Press("id:focus-workspace-" + a.Workspace.ID)
	a.WaitFor("id:pane-deploy", wait)
	a.Screenshot("deploy")
	a.Press("id:focus-back")
	a.WaitFor("id:ops-refresh", wait)
	if a.Find("id:focus-search").Text != a.Workspace.Cwd {
		t.Fatal("deployment lost the workspace filter")
	}
}

func TestOpsAttention(t *testing.T) {
	a := focused.Start(t, shell.Client, "ops", true)
	const wait = 20 * time.Second
	row := "id:ops-task-" + a.Second.ID
	a.WaitFor(row, wait)
	a.WaitFor(row+" >> text:/Needs me/", wait)
	a.WaitFor("text:Running   0", wait)
	a.WaitFor("text:Needs me   1", wait)
	a.WaitFor("id:settings-node-local-runs >> text:/^[0-9]+ sessions?$/", wait)
	a.Settle()
	a.Screenshot("ops-attention")
	a.Press("id:ops-filter-running")
	a.WaitForGone(row, wait)
	a.WaitFor("id:ops-no-matches", wait)
	a.Press("id:ops-filter-needs-input")
	a.WaitFor(row, wait)
	a.Press(row)
	a.WaitFor("id:focus-back", wait)
	a.Press("id:focus-back")
	a.WaitFor(row, wait)
}

func TestLocalDeploymentConfig(t *testing.T) {
	checkConfig(t, focused.Start(t, shell.Client, "ops", false))
}

func TestLiveOps(t *testing.T) {
	a := focused.Live(t, shell.Client, "ops")
	const wait = 30 * time.Second
	a.WaitFor("id:ops-refresh", wait)
	a.Press("id:ops-refresh")
	a.WaitFor("text:Running   0", wait)
	prompt, value := a.FileChallenge(t)
	task := a.StartTask(t, "Inspect release metadata", prompt)
	a.WaitFor("text:Running   1", wait)
	a.WaitFor("id:ops-task-"+task.ID, wait)
	a.WaitForReply(t, value)
	a.WaitFor("text:Running   0", wait)
	a.WaitForGone("id:ops-task-"+task.ID, wait)
	checkConfig(t, a)
}

func checkConfig(t *testing.T, a *focused.Team) {
	t.Helper()
	const wait = 30 * time.Second
	path := filepath.Join(a.Workspace.Cwd, protocol.DeployFile)
	write := func(body string) {
		if err := os.WriteFile(path, []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
	}
	write("app: {name: payments}\ntargts: {}\n")
	a.WaitFor("id:focus-workspace-"+a.Workspace.ID, wait)
	a.Press("id:focus-workspace-" + a.Workspace.ID)
	a.WaitFor("id:deploy-file-failed >> text:/targts/", wait)
	write("app: {name: payments, image: 'ghcr.io/acme/payments:1.0', port: 8080}\ntargets:\n  staging: {k8s: {context: staging, namespace: payments}}\n")
	a.WaitFor("id:deploy-target-staging", wait)
	a.Press("id:focus-back")
	a.WaitFor("id:ops-refresh", wait)
}

func TestOpsOpensFailedSession(t *testing.T) {
	const wait = 5 * time.Second
	a := fakehost.Start(t, func(h *fakehost.Host) {
		h.Always(protocol.MsgFetchWorkspacesReq, []protocol.Workspace{{ID: "main", ProjectID: "kaji", Title: "Main"}})
	}, func(cx *core.Scope, app *state.AppState) core.Node {
		return ops.Page(cx, app, focus.WorkspaceQuery(cx, app))
	})
	a.Post(func() {
		a.State.Sessions.Set([]protocol.SessionSnapshot{
			{ID: "build", WorkspaceID: "main", Title: "Build", Status: protocol.SessionStatusRunning},
			{ID: "deploy", WorkspaceID: "main", Title: "Deploy", Status: protocol.SessionStatusError},
		})
	})
	a.WaitFor("id:ops-task-build", wait)
	a.Press("id:ops-filter-failed")
	a.WaitForGone("id:ops-task-build", wait)
	a.WaitFor("id:ops-task-deploy >> text:/Failed/", wait)
	a.Press("id:ops-task-deploy")
	a.WaitUntil(wait, func() bool { return a.State.SelectedSessionID.GetUntracked() == "deploy" })
}
