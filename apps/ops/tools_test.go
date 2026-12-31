//go:build !js

package main

import (
	"github.com/yldm-ai/kaji/apps/ops/internal/shell"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/internal/uitest/focused"
)

func TestOpsKeepsDispatchDraft(t *testing.T) {
	a := focused.Start(t, shell.Client, "", false)
	const wait = 10 * time.Second
	const draft = "Review the release notes"
	a.WaitFor("id:ops-refresh", wait)
	if a.Exists("id:workbench-views") || a.Exists("id:tool-open-chat") || a.Exists("id:tool-close") {
		t.Fatal("Ops mixed in another app")
	}
	focused.Open(a.App, "pilot")
	a.WaitFor("id:home-dispatch", wait)
	a.Type("id:home-dispatch", draft)
	for _, tool := range []string{"automation", "ops", "pilot"} {
		focused.Open(a.App, tool)
	}
	a.WaitFor("id:home-dispatch-input", wait)
	a.WaitFor("id:home-dispatch-bar >> text:payments", wait)
	if a.Exists("id:home-carry") {
		t.Fatal("typing was split between the unassigned and project drafts")
	}
	if got := a.Find("id:home-dispatch-input").Text; got != draft {
		t.Fatalf("draft after switching tools = %q", got)
	}
}

func TestOpsReturnsToRuns(t *testing.T) {
	a := focused.Start(t, shell.Client, "automation", false)
	const wait = 10 * time.Second
	a.WaitFor("id:automation-name", wait)
	a.Type("id:automation-name", "Nightly checks")
	a.Press("id:automation-runs")
	a.WaitFor("id:automations-surface", wait)
	focused.Open(a.App, "ops")
	focused.Open(a.App, "automation")
	a.WaitFor("id:automations-surface", wait)
	a.Press("id:automation-build")
	a.WaitFor("id:automation-name", wait)
	if got := a.Find("id:automation-name").Text; got != "Nightly checks" {
		t.Fatalf("workflow draft after visiting computers = %q", got)
	}
}
