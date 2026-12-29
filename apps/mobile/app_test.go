//go:build !js

package main

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/apps/mobile/internal/mobile"
)

func TestMain(m *testing.M) {
	fixture.Phone = fixture.Client{Boot: mobile.RootWithOptions, Of: func(_ *core.Scope, app *state.AppState) core.Node { return mobile.Root{App: app} }}
	fixture.Main(m)
}
