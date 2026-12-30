//go:build !js

package coordinator

import (
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/base/dragdrop"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fakehost"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestMain(m *testing.M) { nsgotest.Main(m) }

// A side task that does not start comes back in its dialog with the permission that was chosen for it. As a /side command in the composer it would start read-only.
func TestSideTaskThatFailedKeepsItsPermission(t *testing.T) {
	r := fakehost.Start(t, func(h *fakehost.Host) {
		h.Always(protocol.MsgFetchWorkspacesReq, []protocol.Workspace{{ID: "main", ProjectID: "kaji", Cwd: "/kaji", Title: "Main"}})
		h.Answer(protocol.MsgSessionSideChatCreateReq, func(json.RawMessage) (any, string) { return nil, "disk full" })
	}, func(cx *core.Scope, a *state.AppState) core.Node {
		return dragdrop.Area{Children: []core.Node{Page(cx, a)}}
	})
	const wait = 5 * time.Second
	r.Post(func() {
		r.State.Sessions.Set([]protocol.SessionSnapshot{{ID: "chat", WorkspaceID: "main", Title: "Release", Provider: "codex"}})
		r.State.OpenSession("chat")
	})
	r.WaitUntil(wait, func() bool { return r.Exists("id:coord-new-side") && r.Enabled("id:coord-new-side") })
	for range 2 {
		if !r.Exists("id:coord-task") {
			r.Press("id:coord-new-side")
			r.WaitFor("id:coord-task", wait)
			r.Type("id:coord-task", "Fix the release script")
			r.Press("id:coord-write")
		}
		asked := len(r.Host.Got(protocol.MsgSessionSideChatCreateReq))
		r.Press("id:coord-task-submit")
		r.WaitUntil(wait, func() bool { return len(r.Host.Got(protocol.MsgSessionSideChatCreateReq)) == asked+1 })
		r.WaitFor("id:coord-task", wait)
		if got := r.Find("id:coord-task").Text; got != "Fix the release script" {
			t.Fatalf("the task came back as %q", got)
		}
	}
	for i, raw := range r.Host.Got(protocol.MsgSessionSideChatCreateReq) {
		var req protocol.SideChatCreateRequest
		if err := json.Unmarshal(raw, &req); err != nil || !req.AllowChanges || req.Prompt != "Fix the release script" {
			t.Errorf("attempt %d asked for %+v, %v", i+1, req, err)
		}
	}
	if draft := r.State.Chat.Draft(r.State.Chat.SessionDraftKey("chat")).Text; draft != "" {
		t.Errorf("the composer holds %q as well", draft)
	}
}

// When the user has left the page before the answer, no dialog can come back, and the task is in the composer of its chat.
func TestSideTaskThatFailedLaterIsInTheComposer(t *testing.T) {
	held := make(chan struct{})
	answer := sync.OnceFunc(func() { close(held) })
	defer answer()
	shown := (*core.Signal[bool])(nil)
	r := fakehost.Start(t, func(h *fakehost.Host) {
		h.Always(protocol.MsgFetchWorkspacesReq, []protocol.Workspace{{ID: "main", ProjectID: "kaji", Cwd: "/kaji", Title: "Main"}})
		h.Answer(protocol.MsgSessionSideChatCreateReq, func(json.RawMessage) (any, string) {
			<-held
			return nil, "disk full"
		})
	}, func(cx *core.Scope, a *state.AppState) core.Node {
		shown = core.NewSignal(cx, true)
		return dragdrop.Area{Children: []core.Node{core.Show{When: shown.Get, Then: func(cx *core.Scope) core.Node { return Page(cx, a) }}}}
	})
	const wait = 5 * time.Second
	r.Post(func() {
		r.State.Sessions.Set([]protocol.SessionSnapshot{{ID: "chat", WorkspaceID: "main", Title: "Release", Provider: "codex"}})
		r.State.OpenSession("chat")
	})
	r.WaitUntil(wait, func() bool { return r.Exists("id:coord-new-side") && r.Enabled("id:coord-new-side") })
	r.Press("id:coord-new-side")
	r.WaitFor("id:coord-task", wait)
	r.Type("id:coord-task", "Fix the release script")
	r.Press("id:coord-task-submit")
	r.WaitUntil(wait, func() bool { return len(r.Host.Got(protocol.MsgSessionSideChatCreateReq)) == 1 })
	r.Post(func() { shown.Set(false) })
	r.WaitForGone("id:coordinator", wait)
	answer()
	draft := func() string { return r.State.Chat.Draft(r.State.Chat.SessionDraftKey("chat")).Text }
	r.WaitUntil(wait, func() bool { return draft() != "" })
	if got := draft(); got != "/side Fix the release script" {
		t.Errorf("the composer holds %q", got)
	}
}
