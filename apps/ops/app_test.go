//go:build !js

package main

import (
	"github.com/yldm-ai/kaji/apps/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/apps/internal/uitest/focused"
	"github.com/yldm-ai/kaji/apps/ops/internal/shell"
	"testing"
	"time"
)

func TestMain(m *testing.M) { fixture.Main(m) }

func TestFocusedOps(t *testing.T) {
	a := focused.Start(t, shell.Client, false)
	const wait = 15 * time.Second
	a.WaitFor("id:settings-nodes", wait)
	a.Press("id:ops-refresh")
	a.WaitFor("id:focus-workspace-"+a.Workspace.ID, wait)
	a.Screenshot("ops")
	a.Press("id:focus-workspace-" + a.Workspace.ID)
	a.WaitFor("id:pane-deploy", wait)
	a.Screenshot("deploy")
	a.Press("id:focus-back")
	a.WaitFor("id:ops-refresh", wait)
}
