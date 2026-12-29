//go:build !js

package main

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/companion/internal/mobile"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fixture"
)

func TestMain(m *testing.M) {
	fixture.Phone = fixture.Client{Boot: mobile.RootWithOptions, Of: func(_ *core.Scope, app *state.AppState) core.Node { return mobile.Root{App: app} }}
	fixture.Main(m)
}
