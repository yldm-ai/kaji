//go:build !js

package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/coordinator/internal/shell"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestMain(m *testing.M) { fixture.Main(m) }

func TestCoordinateTasks(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return shell.RootWithOptions(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
	}, nsgotest.Size(1440, 860), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Environment(core.Environment{Locale: "en"}), fixture.EnglishStorage(nil))
	cl := fixture.DialTestDaemon(t, d)
	sessions := func() []protocol.SessionSnapshot {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		list, err := cl.ListSessions(ctx, "", true)
		if err != nil {
			t.Fatal(err)
		}
		return list
	}
	const wait = 8 * time.Second
	app.WaitFor("id:welcome-start-demo", wait)
	app.Press("id:coord-welcome")
	app.WaitFor("id:coord-new-workspace", wait)
	app.Press("id:coord-new-workspace")
	app.WaitFor("id:new-workspace-dialog", wait)
	app.Key("escape")
	app.WaitForGone("id:new-workspace-dialog", wait)
	app.Press("id:welcome-start-demo")
	app.WaitFor("text:Analysis for", fixture.DemoStart)
	app.Type("id:session-composer", "Plan the next release")
	start := func(task, previous string, write bool) protocol.SessionSnapshot {
		t.Helper()
		app.Press("id:coord-new-side")
		app.WaitFor("id:coord-task", wait)
		app.Type("id:coord-task", task)
		if write {
			app.Press("id:coord-write")
		}
		app.Press("id:coord-task-submit")
		app.WaitFor("id:session-conversation >> text:"+task+" >> nth=0", wait)
		app.WaitUntil(wait, func() bool { return app.Enabled("id:coord-return") })
		for _, a := range sessions() {
			if a.SideChatOf != "" && a.ID != previous {
				if a.ReadOnly == write || a.ParentSessionID != a.SideChatOf {
					t.Fatalf("unexpected permissions or parent for %s", a.ID)
				}
				app.WaitFor("id:coord-side-"+a.ID, wait)
				return a
			}
		}
		t.Fatal("missing task")
		return protocol.SessionSnapshot{}
	}
	first := start("Which files did you inspect?", "", false)
	second := start("Check the release tests", first.ID, true)
	if first.SideChatOf != second.SideChatOf {
		t.Fatal("the second task is nested under the first")
	}
	app.Press("id:coord-side-" + first.ID)
	app.WaitFor("id:session-conversation >> text:Which files did you inspect? >> nth=0", wait)
	app.WaitUntil(wait, func() bool { return app.Enabled("id:coord-return") })
	if app.Exists("id:track-pill-side-chats") || app.Exists("id:pane-side-chat") {
		t.Fatal("duplicate side chat navigation")
	}
	app.Settle()
	app.Screenshot("coordinator/parallel")
	app.Press("id:side-chat-allow-changes")
	app.WaitUntil(wait, func() bool {
		for _, a := range sessions() {
			if a.ID == first.ID && !a.ReadOnly {
				return true
			}
		}
		return false
	})
	app.Press("id:coord-return")
	app.WaitFor("id:session-composer >> id:composer-context-attachment-side_chat_result", wait)
	app.WaitUntil(wait, func() bool { return app.Find("id:session-composer-input").Text == "Plan the next release" })
	app.Settle()
	app.Screenshot("coordinator/review")
	app.Type("id:coord-search", "release")
	app.WaitForGone("id:coord-side-"+first.ID, wait)
	app.Press("id:coord-side-" + second.ID)
	app.WaitFor("id:session-conversation >> text:Check the release tests >> nth=0", wait)
	app.Press("id:coord-rename")
	app.WaitFor("id:coord-name", wait)
	app.Type("id:coord-name", " release checklist")
	app.Press("id:coord-name-submit")
	app.WaitUntil(wait, func() bool {
		for _, a := range sessions() {
			if a.ID == second.ID && strings.Contains(a.Title, "checklist") {
				return true
			}
		}
		return false
	})
	app.Press("id:coord-archive")
	app.WaitForGone("id:coord-side-"+second.ID, wait)
	app.WaitFor("id:session-composer >> id:composer-context-attachment-side_chat_result", wait)
	app.Press("id:coord-choose")
	app.WaitFor("id:coord-start-"+first.WorkspaceID, wait)
	app.Press("id:coord-start-" + first.WorkspaceID)
	app.WaitForGone("id:coord-return", wait)
	app.WaitUntil(wait, func() bool { return !app.Enabled("id:coord-new-side") })
	app.Press("id:coord-choose")
	app.WaitFor("id:coord-open-"+first.SideChatOf, wait)
	app.Press("id:coord-open-" + first.SideChatOf)
	app.WaitFor("id:coord-side-"+first.ID, wait)
	app.WaitFor("id:session-composer >> id:composer-context-attachment-side_chat_result", wait)
	app.Press("id:coord-settings")
	app.WaitFor("id:screen-settings", wait)
	app.Press("id:coord-main")
	app.WaitFor("id:session-composer-input", wait)
	app.Press("id:session-composer-input")
	app.Key("enter")
	app.WaitFor("id:session-conversation >> text:Plan the next release >> nth=0", wait)
	app.WaitForGone("id:session-composer >> id:composer-context-attachment-side_chat_result", wait)
}
