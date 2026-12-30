//go:build !js

package main

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/desktop"
	"github.com/yldm-ai/kaji/apps/internal/uitest/focused"
	"github.com/yldm-ai/kaji/apps/muse/internal/shell"
	"testing"
	"time"
)

func TestMuseStartsWithMainChat(t *testing.T) {
	a := focused.Start(t, shell.Client, "", false)
	const wait = 10 * time.Second
	a.WaitFor("id:coord-main", wait)
	if a.Exists("id:workbench-views") || a.Exists("id:tool-open-ops") || a.Exists("id:tool-close") {
		t.Fatal("Muse mixed in another app")
	}
	for _, id := range []string{"chat", "inbox", "flow", "canvas", "coordinator"} {
		focused.Open(a.App, id)
	}
	a.WaitFor("id:coord-main", wait)
}

func TestMuseDestinationReturnsToChats(t *testing.T) {
	var surface desktop.Surface
	client := shell.Client
	client.Layout = func(cx *core.Scope, app *state.AppState) desktop.Surface {
		surface = shell.Client.Layout(cx, app)
		return surface
	}
	a := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return desktop.RootWithOptions(cx, client, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
	}, nsgotest.Size(1020, 640), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))
	const wait = 5 * time.Second
	a.WaitFor("id:coord-main", wait)
	x := a.Find("id:tool-open-chat").WindowFrame().Origin.X
	a.Post(func() { surface.OpenDesk(state.NavProjects) })
	a.WaitFor("id:focus-destination", wait)
	a.WaitFor("id:focus-back", wait)
	if a.Find("id:tool-open-chat").WindowFrame().Origin.X != x {
		t.Fatal("the back button moved the product tabs")
	}
	a.Press("id:focus-back")
	a.WaitFor("id:coord-main", wait)
}
