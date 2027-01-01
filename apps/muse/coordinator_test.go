//go:build !js

package main

import (
	"context"
	"github.com/yldm-ai/kaji/apps/muse/internal/shell"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/desktop"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/apps/internal/uitest/focused"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestCoordinateTasks(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return desktop.RootWithOptions(cx, shell.Client, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
	}, nsgotest.Size(1440, 860), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Environment(core.Environment{Locale: "en"}), fixture.EnglishStorage(nil))
	focused.Open(app, "coordinator")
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
	app.WaitFor("id:session-conversation >> text:Analysis for", fixture.DemoStart)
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

func TestLiveCoordinateTasks(t *testing.T) {
	a := focused.Live(t, shell.Client, "coordinator")
	prompt, value := a.FileChallenge(t)
	main := a.StartTask(t, "Coordinate release", "Reply only Ready for review. Do not use tools.")
	a.WaitForReply(t, "Ready for review")
	const wait = 20 * time.Second
	a.WaitUntil(wait, func() bool { return a.Exists("id:coord-welcome") || a.Exists("id:coord-choose") })
	if !a.Exists("id:coord-new-side") || !a.Enabled("id:coord-new-side") {
		if a.Exists("id:coord-welcome") {
			a.Press("id:coord-welcome")
		} else {
			a.Press("id:coord-choose")
		}
		open := "id:coord-open-" + main.ID
		a.WaitFor(open, wait)
		a.Press(open)
	}
	a.WaitFor("id:session-composer-input", wait)
	const draft = "Reply with just the release identifier from the attached side chat result. Do not use tools."
	a.Type("id:session-composer", draft)
	assign := func(task, answer string) protocol.SessionSnapshot {
		t.Helper()
		a.Press("id:coord-new-side")
		a.WaitFor("id:coord-task", wait)
		a.Type("id:coord-task", task)
		a.Press("id:coord-task-submit")
		side := a.WaitForReply(t, answer)
		if side.SideChatOf != main.ID || side.ParentSessionID != main.ID || !side.ReadOnly {
			t.Fatal("expected a read-only sibling under the main task")
		}
		a.WaitFor("id:coord-side-"+side.ID, wait)
		return side
	}
	first := assign(prompt, value)
	second := assign("What is 47 times 83? Return only the four digits. Do not use tools.", "3901")
	if second.ID == first.ID {
		t.Fatal("reused first task")
	}
	a.Press("id:coord-side-" + first.ID)
	a.WaitFor("id:session-conversation >> text:"+value+" >> nth=0", wait)
	a.WaitUntil(wait, func() bool { return a.Enabled("id:coord-return") })
	a.Press("id:coord-return")
	a.WaitFor("id:session-composer >> id:composer-context-attachment-side_chat_result", wait)
	a.WaitUntil(wait, func() bool { return a.Find("id:session-composer-input").Text == draft })
	a.Press("id:session-composer >> id:session-composer-send")
	a.WaitUntil(150*time.Second, func() bool {
		s, err := a.Client.GetSession(t.Context(), main.ID)
		if err != nil {
			t.Fatal(err)
		}
		if s.LastError != "" {
			t.Fatal(s.LastError)
		}
		return strings.Contains(s.LastAssistantText, value)
	})
}
