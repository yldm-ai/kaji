//go:build !js

package modals

import (
	"errors"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestMirrorSaysWhyNoFolderCanBeChosen has the folder picker of the mirror dialog fail.
func TestMirrorSaysWhyNoFolderCanBeChosen(t *testing.T) {
	const why = "the folder picker could not open"
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st := state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		st.Mirror.Source.Set(&state.MirrorSource{HostName: "Studio", Workspace: protocol.Workspace{ID: "w", Title: "Fix the login"}})
		return core.Group{workspaceMirrorDialog(cx, st), ui.Toasts{Toaster: st.Toasts}}
	}, nsgotest.Size(900, 844), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Locale: "en"}))
	app.Settle()
	app.SetPickError(errors.New(why))
	app.Press("id:workspace-mirror-browse")
	app.Settle()
	if len(app.DirectoryPicks) != 1 || !app.Exists("text:"+why) {
		t.Errorf("%d folder picks, and the failure is said: %v", len(app.DirectoryPicks), app.Exists("text:"+why))
	}
}
