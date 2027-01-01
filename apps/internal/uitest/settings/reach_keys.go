//go:build !js

package settings

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fixture"
)

// ReachKeys reaches the message, the branches, usage and a side chat by key, and finds their keys in the command center.
func ReachKeys(t *testing.T) {
	app, _ := fixture.StartTestApp(t, 1280, 860, nsgotest.Environment(core.Environment{OS: core.OSMacOS}))
	app.WaitFor("id:welcome-start-demo", 5*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("id:workspace-surface >> text:Analysis for", 10*time.Second)
	app.WaitFor("id:btn-branch-switcher", 10*time.Second)

	app.Key("mod+k")
	app.WaitFor("id:command-center-palette", 3*time.Second)
	app.Type("id:command-center-palette >> role:textbox", "write a mess")
	app.WaitFor("id:command-center-palette >> text:Write a message", 3*time.Second)
	app.Settle()
	app.Screenshot("reach-keys/command-center")
	app.Key("escape")
	app.Key("escape")
	app.WaitForGone("id:command-center-palette", 3*time.Second)

	app.Key("mod+shift+i")
	app.WaitFor("id:usage-modal", 3*time.Second)
	app.Key("escape")
	app.WaitForGone("id:usage-modal", 3*time.Second)

	app.Key("mod+i")
	app.WaitUntil(3*time.Second, func() bool { return app.Find("id:session-composer-input").Focused })

	app.Key("mod+shift+b")
	app.WaitFor("text:New branch", 3*time.Second)
	app.Settle()
	app.Screenshot("reach-keys/branches")
	app.Key("escape")
	app.WaitForGone("text:New branch", 3*time.Second)

	app.Key("mod+alt+s")
	app.WaitFor("id:pane-side-chat", 5*time.Second)
}
