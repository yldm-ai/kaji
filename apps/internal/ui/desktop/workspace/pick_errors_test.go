//go:build !js

package workspace

import (
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestAttachingSaysWhyItFailed has the file picker fail at each place of a conversation that attaches files.
func TestAttachingSaysWhyItFailed(t *testing.T) {
	const why = "the file picker could not open"
	question := state.SlotCard{Kind: state.SlotQuestion, Session: protocol.SessionSnapshot{ID: "main", WorkspaceID: "w"}, Question: protocol.SessionQuestionRequest{ID: "q", SessionID: "main", Kind: "question", Questions: []protocol.SessionQuestionItem{{Question: "Which one?"}}}}
	for _, place := range []struct {
		name, button string
		node         func(*core.Scope, *state.AppState) core.Node
	}{
		{"composer", "btn-attach-file", func(cx *core.Scope, app *state.AppState) core.Node { return composerAccessories(cx, app, &core.Ref{}) }},
		{"side chat", "side-chat-attach", sideChatPane},
		{"question", "question-attach-0", func(cx *core.Scope, app *state.AppState) core.Node {
			return questionFormCard(cx, app, question, func() bool { return true }, false)
		}},
	} {
		t.Run(place.name, func(t *testing.T) {
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				st := state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
				st.UseWorkbench()
				st.Workspaces.Set([]protocol.Workspace{{ID: "w", Title: "Fix the login", Cwd: "/work"}})
				st.SelectedWorkspaceID.Set("w")
				st.Sessions.Set([]protocol.SessionSnapshot{{ID: "main", WorkspaceID: "w"}, {ID: "one", WorkspaceID: "w", SideChatOf: "main"}})
				st.OpenSideChat("one")
				return core.View{Style: core.Style{FlexGrow: 1}, Children: []core.Node{place.node(cx, st), ui.Toasts{Toaster: st.Toasts}}}
			}, nsgotest.Size(900, 844), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Locale: "en"}))
			app.Settle()
			// Without a file nothing is said.
			app.Press("id:" + place.button)
			app.Settle()
			if len(app.FilePicks) != 1 || app.Exists("text:"+why) {
				t.Fatalf("%d picks, and the failure is said before it happened: %v", len(app.FilePicks), app.Exists("text:"+why))
			}
			app.SetPickError(errors.New(why))
			app.Press("id:" + place.button)
			app.Settle()
			if !app.Exists("text:" + why) {
				t.Error("nothing says why no file can be chosen")
			}
		})
	}
}

// TestTheMessageBoxTakesAFileWithoutAPath picks a file in a browser, which names no path.
func TestTheMessageBoxTakesAFileWithoutAPath(t *testing.T) {
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		st.UseWorkbench()
		st.Workspaces.Set([]protocol.Workspace{{ID: "w", Title: "Fix the login", Cwd: "/work"}})
		st.SelectedWorkspaceID.Set("w")
		return core.View{Style: core.Style{FlexGrow: 1}, Children: []core.Node{composerAccessories(cx, st, &core.Ref{})}}
	}, nsgotest.Size(900, 844), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Locale: "en"}))
	app.PickFiles = func(nsgotest.FilePick) []core.File {
		return []core.File{{Name: "notes.txt", MIME: "text/plain", Size: 5, Opener: func() (io.ReadCloser, error) { return io.NopCloser(strings.NewReader("notes")), nil }}}
	}
	app.Settle()
	app.Press("id:btn-attach-file")
	app.Settle()
	// Without a computer it stays among the files to send again.
	if ups := st.Chat.Uploads(); len(app.FilePicks) != 1 || len(ups) != 1 || ups[0].Name != "notes.txt" {
		t.Fatalf("%d picks, waiting %+v", len(app.FilePicks), ups)
	}
}
