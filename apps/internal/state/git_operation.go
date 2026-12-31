package state

import (
	"context"
	"errors"
	"maps"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// gitOperationTimeout bounds going on with an operation or giving it up. The daemon gives git two minutes, and its answer has to arrive.
const gitOperationTimeout = 3 * time.Minute

// operates reports that the host can end an operation that waits in a checkout, and that the user may have it do so (tracked).
func (g *GitRecoveryState) operates() bool {
	info := g.app.ServerInfo.Get()
	return info.Features.CheckoutOperation && info.Access.Allows(protocol.PermWorkspaceWrite)
}

// Operating is what Operate does in the selected workspace's checkout, "" when nothing (tracked).
func (g *GitRecoveryState) Operating() protocol.CheckoutOperationAction {
	return g.operating.Get()[g.app.CheckoutID()]
}

// CanContinue reports whether the paused operation can go on: every conflict is resolved and nothing else runs in the checkout (tracked).
func (g *GitRecoveryState) CanContinue() bool {
	f := g.Active()
	return f != nil && f.Operable && len(f.ConflictFiles) == 0 && !g.Busy()
}

// Operate goes on with the operation that f shows, or gives it up, in the checkout f is about, whatever is selected by now. The next conflict comes to the card with the status of the checkout, and so does a commit hook that refuses.
func (g *GitRecoveryState) Operate(f GitFailure, action protocol.CheckoutOperationAction) {
	ws := g.app.workspaceByID(f.WorkspaceID)
	cl := g.app.askedClient()
	if cl == nil || ws == nil {
		return
	}
	w := *ws
	if w.Cwd != f.Cwd {
		w.Cwd, w.BaseBranch = f.Cwd, ""
	}
	id := g.app.checkoutIDOf(w)
	if g.inFlight.GetUntracked()[id] > 0 {
		return
	}
	done := g.BeginCheckoutOp(w)
	set := func(a protocol.CheckoutOperationAction) {
		g.operating.Update(func(m map[string]protocol.CheckoutOperationAction) map[string]protocol.CheckoutOperationAction {
			out := maps.Clone(m)
			if out[id] = a; a == "" {
				delete(out, id)
			}
			return out
		})
	}
	set(action)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), gitOperationTimeout)
		defer cancel()
		resp, err := cl.CheckoutOperation(ctx, protocol.CheckoutOperationRequest{Cwd: w.Cwd, Action: action, Operation: f.Operation})
		g.app.Scope.Post(func() {
			done()
			set("")
			g.tellOperation(w, resp, err)
			g.app.RefreshWorkspaceSurface(w.ID, w.Cwd, w.BaseBranch)
		})
	}()
}

// tellOperation says what the card does not show of an Operate that ended.
func (g *GitRecoveryState) tellOperation(w protocol.Workspace, resp protocol.CheckoutOperationResponse, err error) {
	cx := g.app.Scope
	if len(resp.Skipped) > 0 {
		g.app.NotifyInfo(locales.GitOperationSkipped(cx, strings.Join(resp.Skipped, ", ")))
	}
	if resp.KeptRef != "" {
		g.app.NotifyInfo(locales.GitOperationKept(cx, strings.Join(resp.KeptFiles, ", "), resp.KeptRef))
	}
	if resp.StashKept {
		g.app.NotifyInfo(locales.GitOperationStash(cx))
	}
	if err == nil {
		return
	}
	var ce *protocol.CheckoutError
	if errors.As(err, &ce) {
		switch {
		case ce.Code == protocol.CheckoutErrNoOperation:
			g.app.NotifyInfo(locales.GitOperationOver(cx))
			return
		case ce.Code == protocol.CheckoutErrMergeConflict && resp.At != "":
			g.app.NotifyInfo(locales.GitOperationNextConflict(cx, resp.At))
			return
		}
	}
	if !g.RecordFailure(w, err, "", "") {
		g.app.NotifyError(err.Error())
	}
}
