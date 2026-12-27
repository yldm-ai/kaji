//go:build !js

package screens

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestAProjectOfAWindowsHostShowsItsFolder(t *testing.T) {
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st := state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1/ws", SkipFirstRun: true})
		item := func() state.HomeProject {
			return state.HomeProject{Project: protocol.Project{ID: "p1", Path: `C:\work\shop`}}
		}
		return projectCard(cx, st, item, func() core.Points { return 400 }, func(string) {})
	}, nsgotest.Size(400, 200), nsgotest.Idiom(core.IdiomDesktop))
	for _, text := range []string{`text:"shop"`, `text:"C:/work"`} {
		if !app.Exists(text) {
			t.Errorf("the card does not show %s", text)
		}
	}
}
