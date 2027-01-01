//go:build !js

package sessions

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// ArchivedConversationKeepsItsCard covers a workspace whose only conversation is archived, with a daemon and an app that start after that and so have it in no list: its card says what the conversation was about, and a press opens it as it was.
func ArchivedConversationKeepsItsCard(t *testing.T) {
	home := t.TempDir()
	serve := func() *server.Daemon {
		d, err := server.Start(server.Options{HomeDir: home, ListenAddr: "127.0.0.1:0"})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { d.Close() })
		return d
	}
	d := serve()
	start := func() (*nsgotest.App, *state.AppState) {
		var st *state.AppState
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			st = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
			return fixture.RootOf(cx, st)
		}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop), fixture.EnglishStorage(nil))
		return app, st
	}
	app, st := start()
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("id:workspace-surface >> text:Analysis for >> nth=0", 5*time.Second)
	id, ws := fixture.ReadState(app, st.SelectedSessionID.GetUntracked), fixture.ReadState(app, st.SelectedWorkspaceID.GetUntracked)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cl := fixture.DialTestDaemon(t, d)
	app.Post(func() { st.ArchiveSession(id) })
	app.WaitUntil(5*time.Second, func() bool {
		a, err := cl.GetSession(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return a.Archived
	})

	// A daemon that starts again tells nobody of an archived conversation.
	d.Close()
	d = serve()
	cl = fixture.DialTestDaemon(t, d)
	app, st = start()
	row := "id:ws-row-" + ws
	app.WaitFor(row, 5*time.Second)
	// The demo has a name of its own, which the title of the conversation does not replace.
	app.WaitFor(row+" >> text:Analysis for", 5*time.Second)
	if listed := fixture.ReadState(app, st.Sessions.GetUntracked); slices.ContainsFunc(listed, func(a protocol.SessionSnapshot) bool { return a.ID == id }) {
		t.Fatal("the app has the archived conversation in its list, so this covers nothing")
	}
	app.Settle()
	app.Screenshot("archived-conversations/card")
	app.Press(row)
	app.WaitFor("id:session-archived-callout", 5*time.Second)
	app.WaitFor("id:workspace-surface >> text:Analysis for >> nth=0", 5*time.Second)
	if a, err := cl.GetSession(ctx, id); err != nil || !a.Archived {
		t.Fatalf("opening the card restored the conversation: %v", err)
	}
}
