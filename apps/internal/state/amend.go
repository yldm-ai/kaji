package state

import (
	"context"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// CanAmend reports whether the host can write the last commit of a checkout anew for this client (tracked). LastCommit says whether one checkout's can be.
func (s *AppState) CanAmend() bool {
	info := s.ServerInfo.Get()
	return info.Features.AmendCommit && info.Access.Allows(protocol.PermWorkspaceWrite)
}

// AmendChanges stages sel and writes the last commit anew with it. hash is the commit that message was written for.
func AmendChanges(ctx context.Context, cl *client.Client, cwd string, sel CommitSelection, hash, message string) error {
	if err := StageSelection(ctx, cl, cwd, sel); err != nil {
		return err
	}
	return cl.Amend(ctx, protocol.CheckoutAmendRequest{Cwd: cwd, Hash: hash, Message: message})
}

// HasOwnCommit reports whether the checkout has a commit that its upstream lacks, or has no upstream (tracked).
func (sh *ShipState) HasOwnCommit() bool {
	ws, st := sh.app.GitWorkspace(), sh.app.CheckoutStatus.Get()
	return ws != nil && st != nil && st.Cwd == ws.Cwd && st.HeadSHA != "" && !GitStopped(st) && (st.Ahead > 0 || st.Upstream == "")
}
