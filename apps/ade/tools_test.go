//go:build !js

package main

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/internal/uitest/focused"
)

func TestDesktopToolsShareDraft(t *testing.T) {
	a := focused.Start(t, "pilot", false)
	const wait = 10 * time.Second
	const draft = "Review the release notes"
	a.WaitFor("id:home-dispatch", wait)
	a.Type("id:home-dispatch", draft)
	for _, tool := range []string{"inbox", "chat", "coordinator", "flow", "canvas", "arena", "review", "automation", "ops", "pilot"} {
		focused.Open(a.App, tool)
	}
	a.WaitFor("id:home-dispatch-input", wait)
	if got := a.Find("id:home-dispatch-input").Text; got != draft {
		t.Fatalf("draft after switching tools = %q", got)
	}
	a.Press("id:tool-close")
	a.WaitFor("id:ade-console", wait)
	a.WaitFor("id:workbench-views", wait)
	a.Press("id:workbench-views")
	a.WaitFor("id:tool-open-chat", wait)
	a.Settle()
	a.Screenshot("desktop-tools/menu")
}
