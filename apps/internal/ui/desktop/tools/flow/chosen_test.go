//go:build !js

package flow

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/base/dragdrop"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fakehost"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A session chosen in the command center while a task is open is the one the user gets. The board neither brings its own back nor keeps the workspace.
func TestChosenSessionLeavesTheTask(t *testing.T) {
	var board *Board
	started := time.Now()
	r := fakehost.Start(t, func(h *fakehost.Host) {
		h.Always(protocol.MsgFetchWorkspacesReq, []protocol.Workspace{{ID: "task", ProjectID: "kaji", Cwd: "/kaji/task", Title: "Task"}, {ID: "main", ProjectID: "kaji", Cwd: "/kaji", Title: "Main"}})
		h.Always(protocol.MsgBoardListReq, protocol.BoardListResponse{Boards: []protocol.Board{{ID: "main", ProjectID: "kaji", Name: "Main"}}})
		h.Always(protocol.MsgBoardCardListReq, protocol.BoardCardListResponse{Board: protocol.Board{ID: "main", ProjectID: "kaji", Name: "Main"}, Cards: []protocol.BoardCard{{ID: "card", BoardID: "main", Title: "Health check", Status: protocol.BoardInReview, WorkspaceID: "task", SessionID: "work", StartedAt: &started}}})
	}, func(cx *core.Scope, a *state.AppState) core.Node {
		board = NewBoard(cx)
		return dragdrop.Area{Children: []core.Node{board.Page(cx, a)}}
	})
	const wait = 5 * time.Second
	r.Post(func() {
		r.State.Sessions.Set([]protocol.SessionSnapshot{{ID: "work", WorkspaceID: "task", Title: "Health check", Provider: "codex"}, {ID: "other", WorkspaceID: "main", Title: "Release", Provider: "codex"}})
	})
	r.WaitFor("id:flow-open-card", wait)
	keeps := func() bool {
		return core.Untracked(r.State.Scope, func() bool { return board.Keeps(r.State.ActiveNav.Get()) })
	}
	r.Press("id:flow-open-card")
	r.WaitUntil(wait, func() bool { return r.State.SelectedSessionID.GetUntracked() == "work" })
	r.Settle()
	if !r.Exists("id:flow-detail") || !keeps() {
		t.Fatal("the board does not show its own task")
	}
	r.Post(func() { r.State.OpenSession("other") })
	r.WaitForGone("id:flow-detail", wait)
	if got := r.State.SelectedSessionID.GetUntracked(); got != "other" || keeps() {
		t.Errorf("session %q shows, and the board keeps the workspace: %t", got, keeps())
	}
}
