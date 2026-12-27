//go:build !js

package orders

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestAProjectWithoutANameIsCalledByItsFolder has a project of a Windows host in the list of projects and over the keyboard.
func TestAProjectWithoutANameIsCalledByItsFolder(t *testing.T) {
	project := protocol.Project{ID: "p1", Path: `C:\work\shop`}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st := state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1/ws", SkipFirstRun: true})
		st.Projects.Set([]protocol.Project{project})
		w := &WorkCompose{App: st, To: core.NewSignal(cx, WorkTo{Key: "claude", Provider: "claude"})}
		return core.View{Children: []core.Node{
			core.View{TestID: "row", Children: []core.Node{phoneProjectRow(cx, st, func() state.HomeProject { return state.HomeProject{Project: project} }, func() string { return "" }, func(string) {})}},
			core.View{TestID: "chips", Children: []core.Node{w.chips(cx)}},
		}}
	}, nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone))
	for _, text := range []string{`id:row >> text:"shop"`, `id:chips >> text:"shop"`} {
		if !app.Exists(text) {
			t.Errorf("%s is missing", text)
		}
	}
}
