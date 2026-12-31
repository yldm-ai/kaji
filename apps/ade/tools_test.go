//go:build !js

package main

import (
	"github.com/yldm-ai/kaji/apps/internal/ui/desktop"
	"github.com/yldm-ai/kaji/apps/internal/uitest/focused"
	"testing"
	"time"
)

func TestDevelopmentViews(t *testing.T) {
	a := focused.Start(t, desktop.ADE, "", false)
	const wait = 10 * time.Second
	a.WaitFor("id:ade-console", wait)
	a.Press("id:workbench-views")
	a.WaitFor("id:tool-open-arena", wait)
	if a.Exists("id:tool-open-chat") || a.Exists("id:tool-open-ops") {
		t.Fatal("Desktop also offers another app's views")
	}
	a.Settle()
	a.Screenshot("desktop-tools/menu")
	a.Press("id:tool-open-arena")
	a.WaitFor("id:tool-page-arena", wait)
	focused.Open(a.App, "review")
	a.Press("id:tool-close")
	a.WaitFor("id:ade-console", wait)
}

func TestReviewKeepsScopeAndWorkspaceSearch(t *testing.T) {
	a := focused.Start(t, desktop.ADE, "review", false)
	const wait = 10 * time.Second
	a.WaitFor("id:focus-workspace-"+a.Workspace.ID, wait)
	a.Type("id:focus-search", "payments")
	a.Press("id:review-pulls")
	a.WaitFor("id:screen-pull-requests", wait)
	focused.Open(a.App, "arena")
	focused.Open(a.App, "review")
	a.WaitFor("id:screen-pull-requests", wait)
	a.Press("id:review-local")
	a.WaitFor("id:focus-workspace-"+a.Workspace.ID, wait)
	if got := a.Find("id:focus-search").Text; got != "payments" {
		t.Fatalf("workspace search after switching views = %q", got)
	}
}
