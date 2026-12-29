//go:build !js

package main

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/apps/studio/internal/shell"
)

func TestMain(m *testing.M) {
	fixture.Studio = fixture.Client{Boot: shell.RootWithOptions, Of: func(_ *core.Scope, app *state.AppState) core.Node { return shell.Root{App: app} }}
	fixture.Main(m)
}
