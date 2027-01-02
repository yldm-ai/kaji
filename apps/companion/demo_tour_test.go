//go:build !js && !android

package main

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone/shell"
)

// TestDemoPhone goes through the app with the demo computer that is inside it: every tab, a conversation and the settings. It needs nothing of the host, so it also runs in the simulator, where the build of the night is tried (kaji rollout phone now --nightly).
func TestDemoPhone(t *testing.T) {
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return shell.RootWithOptions(cx, client, state.BootOptions{SkipFirstRun: true})
	}, nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone), nsgotest.Storage(map[string]string{}))
	const wait = 15 * time.Second
	app.WaitFor("id:campus-demo", wait)
	app.Press("id:campus-demo")
	app.WaitFor("id:demo-bar", wait)
	open := func(index int, tab string) {
		t.Helper()
		// From iOS 26 the tabs are the system's.
		if app.Exists("id:tab-bar-system") {
			app.SelectTab("id:tab-bar-system", index)
		} else {
			app.Press("id:tab-" + tab)
		}
	}
	shows := func(name, selector string) {
		t.Helper()
		app.WaitFor(selector, wait)
		app.Settle()
		app.Screenshot("demo/" + name)
	}

	open(0, "team")
	shows("team", "id:team-show-projects")
	app.Press("id:team-show-projects")
	shows("projects", "id:team-project-calendar")
	open(2, "spaces")
	shows("spaces", "id:spaces-surface")
	open(3, "hosts")
	shows("hosts", "id:hosts-surface")
	open(1, "control")
	const session = "id:control-row-workspace:demo-workspace-3"
	shows("activity", session)
	app.Press(session)
	shows("conversation", "id:composer-add")
	app.Back()
	app.WaitForGone("id:composer-add", wait)
	app.WaitFor("id:open-settings", wait)
	app.Press("id:open-settings")
	shows("settings", "id:more-list")
	app.Back()
	app.WaitForGone("id:more-list", wait)
}
