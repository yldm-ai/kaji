package main

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone/shell"
)

// An iPhone connects to a computer. The scenarios that embed the desktop daemon run on the host.
func TestMain(m *testing.M) { nsgotest.Main(m) }

func TestUnpairedPhone(t *testing.T) {
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return shell.RootWithOptions(cx, client, state.BootOptions{SkipFirstRun: true})
	}, nsgotest.Storage(map[string]string{}))
	const wait = 15 * time.Second
	app.WaitFor("id:campus-add-host", wait)
	app.Settle()
	app.Screenshot("phone/unpaired")
	app.Press("id:campus-add-host")
	app.WaitFor("id:add-host-dialog", wait)
	app.WaitFor("id:add-host-url", wait)
	app.Settle()
	app.Screenshot("phone/connect")
	app.Back()
	app.WaitForGone("id:add-host-dialog", wait)
	app.WaitFor("id:campus-add-host", wait)
}
