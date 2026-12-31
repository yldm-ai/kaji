package state

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestOperate goes on with a rebase and gives up a merge from the card, on a host that knows the request and on one that does not.
func TestOperate(t *testing.T) {
	app, s, d := startSurfaceApp(t)
	s.SelectWorkspace("a")
	waitSurface(t, app, s, surfaceOf("a"))
	settleAnswers(app)
	// The test says how the checkout stands.
	defer d.hold(protocol.MsgCheckoutStatusReq)()
	g := s.GitRecovery
	active := func() *GitFailure { return core.Untracked(s.Scope, g.Active) }
	status := func(st protocol.CheckoutStatus) {
		st.Cwd, st.IsGitRepo, st.Branch = "/a", true, "feat"
		s.CheckoutStatus.Set(&st)
		app.Settle()
	}
	resolvedMerge := protocol.CheckoutStatus{Operation: protocol.GitOperationMerge, StagedCount: 1}
	rebase := protocol.CheckoutStatus{Operation: protocol.GitOperationRebase, StagedCount: 1}

	status(rebase)
	if f := active(); f == nil || f.Operable || core.Untracked(s.Scope, g.CanContinue) {
		t.Fatalf("with an older host: %+v", f)
	}
	status(resolvedMerge)
	if f := active(); f != nil {
		t.Fatalf("an older host shows %+v", f)
	}
	info := s.ServerInfo.GetUntracked()
	info.Features.CheckoutOperation = true
	info.Access = &protocol.SessionAccess{Permissions: []protocol.DaemonPermission{protocol.PermWorkspaceRead}}
	s.ServerInfo.Set(info)
	if f := active(); f != nil {
		t.Fatalf("who may only read is shown %+v", f)
	}
	info.Access = &protocol.SessionAccess{Permissions: []protocol.DaemonPermission{protocol.PermWorkspaceRead, protocol.PermWorkspaceWrite}}
	s.ServerInfo.Set(info)
	if f := active(); f == nil || !f.Operable || !core.Untracked(s.Scope, g.CanContinue) {
		t.Fatalf("a resolved merge shows %+v", f)
	}
	if NewGitState(s.CheckoutStatus.GetUntracked(), true, false).Conflicted {
		t.Fatal("a resolved merge can no longer be committed")
	}
	status(protocol.CheckoutStatus{Operation: protocol.GitOperationRebase, ConflictFiles: []string{"a.go"}})
	if f := active(); f == nil || !f.Operable || core.Untracked(s.Scope, g.CanContinue) {
		t.Fatalf("a rebase in conflict shows %+v", f)
	}

	// operate answers with resp.
	operate := func(st protocol.CheckoutStatus, action protocol.CheckoutOperationAction, resp protocol.CheckoutOperationResponse) {
		t.Helper()
		status(st)
		s.Toasts.DismissAll()
		app.Advance(time.Second)
		d.reply(protocol.MsgCheckoutOperationReq, resp)
		answerAfter(app, d, protocol.MsgCheckoutOperationReq, func() {
			g.Operate(*active(), action)
			if got := core.Untracked(s.Scope, g.Operating); got != action || !core.Untracked(s.Scope, g.Busy) {
				t.Fatalf("while it runs: %q", got)
			}
			asked := d.times(protocol.MsgCheckoutOperationReq)
			g.Operate(GitFailure{WorkspaceID: "a", Cwd: "/a"}, action)
			if d.times(protocol.MsgCheckoutOperationReq) != asked {
				t.Fatal("a second one started beside it")
			}
		}, func() {})
		app.WaitUntil(5*time.Second, func() bool { return !core.Untracked(s.Scope, g.Busy) })
		if got := core.Untracked(s.Scope, g.Operating); got != "" || d.lastCwd(protocol.MsgCheckoutOperationReq) != "/a" {
			t.Fatalf("afterwards: %q in %q", got, d.lastCwd(protocol.MsgCheckoutOperationReq))
		}
		app.Settle()
	}
	for _, c := range []struct {
		resp protocol.CheckoutOperationResponse
		says string
	}{
		{protocol.CheckoutOperationResponse{Success: true, Skipped: []string{"1a2b3c4 feat: the first"}}, "1a2b3c4 feat: the first"},
		{protocol.CheckoutOperationResponse{Success: true, KeptRef: "refs/kaji/merge-undo/1", KeptFiles: []string{"notes.txt"}}, "refs/kaji/merge-undo/1"},
		{protocol.CheckoutOperationResponse{At: "5d6e7f8 feat: the third", Error: &protocol.CheckoutError{Code: protocol.CheckoutErrMergeConflict, Message: "stopped", ConflictFiles: []string{"a.go"}}}, "Next conflict: 5d6e7f8 feat: the third"},
		{protocol.CheckoutOperationResponse{Error: &protocol.CheckoutError{Code: protocol.CheckoutErrNoOperation, Message: "No rebase waits"}}, "It was already finished or aborted."},
		{protocol.CheckoutOperationResponse{Error: &protocol.CheckoutError{Code: protocol.CheckoutErrNotAllowed, Message: "a.go has other changes."}}, "a.go has other changes."},
	} {
		operate(rebase, protocol.CheckoutOperationContinue, c.resp)
		app.WaitFor("text:"+c.says, 5*time.Second)
	}

	// The hook that refused is in the card for as long as the rebase waits, and asks for no commit of the user's.
	operate(rebase, protocol.CheckoutOperationContinue, protocol.CheckoutOperationResponse{Error: &protocol.CheckoutError{Code: protocol.CheckoutErrCommitHookFailed, Message: "Commit hook failed", Output: "3 tests fail"}})
	status(rebase)
	f := active()
	if f == nil || f.Kind != GitRecoveryCommit || f.Output != "3 tests fail" || !f.Paused || !f.Operable || f.Operation != protocol.GitOperationRebase {
		t.Fatalf("after the hook: %+v", f)
	}
	if p := BuildGitRecoveryPrompt(*f, ""); !strings.Contains(p, "(the one git prepared)") || !strings.Contains(p, "The commit belongs to a rebase that waits") {
		t.Fatalf("prompt: %s", p)
	}
	// Conflicts that came later are what waits now.
	next := rebase
	next.ConflictFiles = []string{"next.go"}
	status(next)
	if f := active(); f == nil || f.Kind != GitRecoveryConflict || !slices.Equal(f.ConflictFiles, next.ConflictFiles) || core.Untracked(s.Scope, g.CanContinue) {
		t.Fatalf("at the next conflict: %+v", f)
	}
	status(protocol.CheckoutStatus{})
	if f := active(); f != nil {
		t.Fatalf("after the rebase the card shows %+v", f)
	}
	status(rebase)
	if f := active(); f == nil || f.Kind != GitRecoveryConflict {
		t.Fatalf("in another rebase: %+v", f)
	}
	// A host that cannot end operations still has the card for the hook that refused the commit of a merge.
	older := s.ServerInfo.GetUntracked()
	older.Features.CheckoutOperation = false
	s.ServerInfo.Set(older)
	status(resolvedMerge)
	g.RecordFailure(protocol.Workspace{ID: "a", Cwd: "/a"}, &protocol.CheckoutError{Code: protocol.CheckoutErrCommitHookFailed, Message: "Commit hook failed", Output: "lint"}, "", "")
	if f := active(); f == nil || f.Kind != GitRecoveryCommit || f.Output != "lint" || f.Operable {
		t.Fatalf("with an older host: %+v", f)
	}
	s.ServerInfo.Set(info)
	operate(resolvedMerge, protocol.CheckoutOperationAbort, protocol.CheckoutOperationResponse{Success: true})
}
