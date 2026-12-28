//go:build !js

package sessions

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// ArchivedConversations covers the way back to an archived conversation: the search finds it and says that it is archived, it opens as it was, Restore or a message puts it back, and Delete removes it for good after a question; and the time after which finished ones are archived is set in the settings.
func ArchivedConversations(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
		return fixture.RootOf(cx, st)
	}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop), fixture.EnglishStorage(nil))
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("text:Analysis for >> nth=0", 5*time.Second)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cl := fixture.DialTestDaemon(t, d)
	id := fixture.ReadState(app, st.SelectedSessionID.GetUntracked)
	archived := func() bool {
		a, err := cl.GetSession(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return a.Archived
	}
	open := func(picture bool) {
		t.Helper()
		if _, err := cl.UpdateSession(ctx, protocol.UpdateSessionRequest{SessionID: id, Title: "Cache research"}); err != nil {
			t.Fatal(err)
		}
		app.Post(func() { st.ArchiveSession(id) })
		app.WaitUntil(5*time.Second, archived)
		fixture.ExpireToasts(app)
		app.Key("mod+shift+f")
		app.WaitFor("id:chat-search-dialog", 3*time.Second)
		// The search still holds its last question.
		app.Clear("id:chat-search-input")
		app.Type("id:chat-search-input", "Cache research")
		match := "id:chat-search-result-" + id + "-0"
		app.WaitFor(match, 10*time.Second)
		app.WaitFor("id:chat-search-archived >> text:Archived", 3*time.Second)
		app.HoverOut()
		app.Settle()
		if picture {
			app.Screenshot("archived-conversations/search")
		}
		app.Press(match)
		app.WaitForGone("id:chat-search-dialog", 3*time.Second)
		app.WaitFor("id:session-archived-callout", 5*time.Second)
		app.WaitFor("text:Analysis for >> nth=0", 5*time.Second)
	}

	// 1. Reading an archived conversation leaves it where it is, Restore brings it back.
	open(true)
	app.Settle()
	app.Screenshot("archived-conversations/open")
	if !archived() {
		t.Fatal("opening an archived conversation restored it")
	}
	app.Press("id:session-restore")
	app.WaitForGone("id:session-archived-callout", 5*time.Second)
	if archived() {
		t.Fatal("the conversation is still archived after Restore")
	}

	// 2. So does a message in it.
	open(false)
	app.Type("id:session-composer-input", "one more thing")
	app.Key("enter")
	app.WaitForGone("id:session-archived-callout", 5*time.Second)
	app.WaitUntil(5*time.Second, func() bool { return !archived() })

	// 3. Deleting one asks first, and then it is gone.
	open(false)
	app.Press("id:session-delete")
	app.WaitFor("id:session-delete-dialog", 3*time.Second)
	app.Settle()
	app.Screenshot("archived-conversations/delete")
	app.Press("id:session-delete-cancel")
	app.WaitForGone("id:session-delete-dialog", 3*time.Second)
	if !archived() {
		t.Fatal("cancelling changed the conversation")
	}
	app.Press("id:session-delete")
	app.WaitFor("id:session-delete-dialog", 3*time.Second)
	app.Press("id:session-delete-confirm")
	app.WaitForGone("id:session-archived-callout", 5*time.Second)
	app.WaitUntil(5*time.Second, func() bool {
		list, err := cl.ListSessions(ctx, "", true)
		if err != nil {
			t.Fatal(err)
		}
		return !slices.ContainsFunc(list, func(a protocol.SessionSnapshot) bool { return a.ID == id })
	})

	// 4. The time after which finished ones are archived.
	app.Post(func() { st.OpenSetting("general.archive-finished") })
	app.WaitFor("id:settings-archive-finished >> text:Off", 5*time.Second)
	app.Press("id:settings-archive-finished")
	app.Press("id:settings-archive-finished-1")
	app.WaitFor("id:settings-archive-finished >> text:After 1 day", 5*time.Second)
	app.Press("id:settings-archive-finished")
	app.Press("id:settings-archive-finished-0")
	app.WaitFor("id:settings-archive-finished >> text:Off", 5*time.Second)
	app.WaitUntil(5*time.Second, func() bool {
		cfg := fixture.ReadState(app, st.DaemonConfig.GetUntracked)
		delay, err := cfg.ArchiveFinishedDelay()
		return err == nil && delay == 0
	})
	app.Settle()
	app.Screenshot("archived-conversations/settings")
	if section := fixture.ReadState(app, st.SettingsSection.GetUntracked); section != state.SettingsGeneral {
		t.Fatalf("the setting opened %q", section)
	}
}
