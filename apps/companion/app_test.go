//go:build !js && !ios

package main

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone/shell"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fixture"
)

func TestMain(m *testing.M) {
	fixture.Phone = fixture.Client{Boot: func(cx *core.Scope, opts state.BootOptions) core.Node { return shell.RootWithOptions(cx, client, opts) }, Of: func(_ *core.Scope, app *state.AppState) core.Node { return shell.Root{Client: client, App: app} }}
	fixture.Main(m)
}
