//go:build !js

package server

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/repo/git"
	"github.com/yldm-ai/kaji/packages/daemon/repo/gitremote"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// handleCheckoutOpsRPC serves the checkout operations ported from Paseo's checkout session (merge to/from base, rename and validate branch, commit diffs, live diff subscriptions, PR auto-merge, CI check details, PR timeline, workspace base branch).
func (d *Daemon) handleCheckoutOpsRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgCheckoutMergeToBaseReq:
		var req protocol.MergeToBaseRequest
		if err := unmarshalWireJSON(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgCheckoutMergeToBaseResp, sm.RequestID, nil, err)
			return true
		}
		if req.BaseRef = d.baseRefFor(req.Cwd, req.BaseRef); req.BaseRef == "" {
			req.BaseRef = d.git.DefaultBranch(ctx, req.Cwd)
		}
		opCwd, err := d.git.MergeToBase(ctx, req)
		resp := checkoutOpResponse(req.Cwd, err)
		resp.OperationCwd = opCwd
		if err == nil {
			resp.BaseBranch, _ = git.MergeTargetBranch(req.BaseRef)
			d.notifyCheckoutMutation(req.Cwd)
			if opCwd != "" && absRoot(opCwd) != absRoot(req.Cwd) {
				d.notifyCheckoutMutation(opCwd)
			}
		}
		d.sendSessionReply(client, protocol.MsgCheckoutMergeToBaseResp, sm.RequestID, resp, nil)
		return true

	case protocol.MsgCheckoutMergeFromBaseReq:
		var req protocol.MergeFromBaseRequest
		if err := unmarshalWireJSON(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgCheckoutMergeFromBaseResp, sm.RequestID, nil, err)
			return true
		}
		req.BaseRef = d.baseRefFor(req.Cwd, req.BaseRef)
		err := d.git.MergeFromBase(ctx, req)
		if err == nil {
			d.notifyCheckoutMutation(req.Cwd)
		}
		d.sendSessionReply(client, protocol.MsgCheckoutMergeFromBaseResp, sm.RequestID, checkoutOpResponse(req.Cwd, err), nil)
		return true

	case protocol.MsgCheckoutLastCommitReq:
		var req protocol.CheckoutLastCommitRequest
		if err := unmarshalWireJSON(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgCheckoutLastCommitResp, sm.RequestID, nil, err)
			return true
		}
		last, err := d.git.LastCommit(ctx, req.Cwd, d.storedBaseRef(req.Cwd))
		d.sendSessionReply(client, protocol.MsgCheckoutLastCommitResp, sm.RequestID, last, err)
		return true

	case protocol.MsgCheckoutAmendReq:
		var req protocol.CheckoutAmendRequest
		if err := unmarshalWireJSON(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgCheckoutAmendResp, sm.RequestID, nil, err)
			return true
		}
		err := d.git.Amend(ctx, req, d.storedBaseRef(req.Cwd))
		d.notifyCheckoutMutation(req.Cwd)
		d.sendSessionReply(client, protocol.MsgCheckoutAmendResp, sm.RequestID, checkoutOpResponse(req.Cwd, err), nil)
		return true

	case protocol.MsgCheckoutRenameBranchReq:
		var req protocol.RenameBranchRequest
		if err := unmarshalWireJSON(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgCheckoutRenameBranchResp, sm.RequestID, nil, err)
			return true
		}
		branch, err := d.git.RenameBranch(ctx, req.Cwd, strings.TrimSpace(req.Branch))
		resp := checkoutOpResponse(req.Cwd, err)
		resp.CurrentBranch = branch
		if err == nil {
			d.syncWorkspaceBranch(req.Cwd, branch)
			d.notifyCheckoutMutation(req.Cwd)
		}
		d.sendSessionReply(client, protocol.MsgCheckoutRenameBranchResp, sm.RequestID, resp, nil)
		return true

	case protocol.MsgCheckoutFetchUpstreamReq:
		var req protocol.CheckoutFetchUpstreamRequest
		_ = unmarshalWireJSON(sm.Data, &req)
		resp, err := d.git.FetchUpstream(ctx, req.Cwd)
		if resp.Moved {
			d.notifyCheckoutMutation(req.Cwd)
		}
		d.sendSessionReply(client, protocol.MsgCheckoutFetchUpstreamResp, sm.RequestID, resp, err)
		return true

	case protocol.MsgCheckoutInitReq:
		var req protocol.CheckoutInitRequest
		_ = unmarshalWireJSON(sm.Data, &req)
		var st protocol.CheckoutStatus
		err := d.git.Init(ctx, req.Cwd)
		if err == nil {
			st, err = d.git.ReadStatus(ctx, req.Cwd, "")
			d.notifyCheckoutMutation(req.Cwd)
		}
		d.sendSessionReply(client, protocol.MsgCheckoutInitResp, sm.RequestID, st, err)
		return true

	case protocol.MsgCheckoutOperationReq:
		var req protocol.CheckoutOperationRequest
		if err := unmarshalWireJSON(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgCheckoutOperationResp, sm.RequestID, nil, err)
			return true
		}
		resp := d.git.Operate(ctx, req)
		// Also after a failure, which can have replayed some commits or found the operation ended elsewhere.
		d.notifyCheckoutMutation(req.Cwd)
		d.sendSessionReply(client, protocol.MsgCheckoutOperationResp, sm.RequestID, resp, nil)
		return true

	case protocol.MsgValidateBranchReq:
		var req protocol.ValidateBranchRequest
		_ = unmarshalWireJSON(sm.Data, &req)
		d.sendSessionReply(client, protocol.MsgValidateBranchResp, sm.RequestID, d.git.ValidateBranch(ctx, req.Cwd, req.BranchName), nil)
		return true

	case protocol.MsgCheckoutCommitDiffReq, protocol.MsgCheckoutCommitFileDiffReq:
		var req protocol.CommitDiffRequest
		_ = unmarshalWireJSON(sm.Data, &req)
		respType := protocol.MsgCheckoutCommitDiffResp
		if sm.Type == protocol.MsgCheckoutCommitFileDiffReq {
			respType = protocol.MsgCheckoutCommitFileDiffResp
			if strings.TrimSpace(req.Path) == "" {
				d.sendSessionReply(client, respType, sm.RequestID, nil, errors.New("path is required"))
				return true
			}
		}
		resp, err := d.git.CommitDiff(ctx, req.Cwd, req.Sha, req.Path, req.OldPath)
		d.sendSessionReply(client, respType, sm.RequestID, resp, err)
		return true

	case protocol.MsgCheckoutDiffSubscribeReq:
		var req protocol.CheckoutDiffSubscribeRequest
		if err := unmarshalWireJSON(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgCheckoutDiffSubscribeResp, sm.RequestID, nil, err)
			return true
		}
		resp, err := d.subscribeCheckoutDiff(ctx, client, req)
		d.sendSessionReply(client, protocol.MsgCheckoutDiffSubscribeResp, sm.RequestID, resp, err)
		return true

	case protocol.MsgCheckoutDiffUnsubscribeReq:
		var req struct {
			SubscriptionID string `json:"subscriptionId"`
		}
		_ = unmarshalWireJSON(sm.Data, &req)
		removed := d.unsubscribeCheckoutDiff(client, req.SubscriptionID)
		d.sendSessionReply(client, protocol.MsgCheckoutDiffUnsubscribeResp, sm.RequestID, rawJSONBool(rawJSONRemovedTrue, rawJSONRemovedFalse, removed), nil)
		return true

	case protocol.MsgCheckoutSetAutoMergeReq:
		var req protocol.SetAutoMergeRequest
		_ = unmarshalWireJSON(sm.Data, &req)
		err := d.git.SetPRAutoMerge(ctx, req.Cwd, req.Number, req.Enabled, req.MergeMethod)
		if err == nil {
			d.notifyCheckoutMutation(req.Cwd)
		}
		d.sendSessionReply(client, protocol.MsgCheckoutSetAutoMergeResp, sm.RequestID, protocol.SetAutoMergeResponse{Cwd: req.Cwd, Enabled: req.Enabled}, err)
		return true

	case protocol.MsgCheckoutCheckDetailsReq:
		var req protocol.CheckDetailsRequest
		_ = unmarshalWireJSON(sm.Data, &req)
		details, err := d.git.CheckDetails(ctx, req)
		d.sendSessionReply(client, protocol.MsgCheckoutCheckDetailsResp, sm.RequestID, details, err)
		return true

	case protocol.MsgPullRequestTimelineReq:
		var req protocol.PullRequestTimelineRequest
		_ = unmarshalWireJSON(sm.Data, &req)
		items, err := d.git.PRTimeline(ctx, req.Cwd, req.Number)
		d.sendSessionReply(client, protocol.MsgPullRequestTimelineResp, sm.RequestID, protocol.PullRequestTimelineResponse{Cwd: req.Cwd, Number: req.Number, Items: items}, err)
		return true

	case protocol.MsgWorkspaceSetBaseBranchReq:
		var req protocol.WorkspaceSetBaseBranchRequest
		_ = unmarshalWireJSON(sm.Data, &req)
		d.sendSessionReply(client, protocol.MsgWorkspaceSetBaseBranchResp, sm.RequestID, d.setWorkspaceBaseBranch(ctx, req), nil)
		return true
	}
	return false
}

func checkoutOpResponse(cwd string, err error) protocol.CheckoutOpResponse {
	return protocol.CheckoutOpResponse{Cwd: cwd, Success: err == nil, Error: git.ToCheckoutError(err)}
}

// checkoutChanged drops what was read of the checkout at cwd before it changed, so nobody who asks from now on is told of the state before.
func (d *Daemon) checkoutChanged(cwd string) {
	d.files.InvalidateGitStatus(cwd)
	d.git.CheckoutChanged()
}

// notifyCheckoutMutation pushes fresh checkout status and diffs after a git mutation, without waiting for the file watcher.
func (d *Daemon) notifyCheckoutMutation(cwd string) {
	d.checkoutChanged(cwd)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if st, err := d.git.ReadStatus(ctx, cwd, d.storedBaseRef(cwd)); err == nil {
			d.noteRepository(ctx, st)
			d.broadcastSessionEvent(protocol.MsgCheckoutStatusEvent, protocol.CheckoutStatusEvent{Cwd: cwd, Status: st})
		}
		d.refreshCheckoutDiffs(absRoot(cwd))
	}()
}

// noteRepository tells the project at the folder of st that it is a git repository, when its folder became one after it was added. A repository without a commit has nothing to make a worktree of, so the project waits for the first one.
func (d *Daemon) noteRepository(ctx context.Context, st protocol.CheckoutStatus) {
	if !st.IsGitRepo || st.HeadSHA == "" {
		return
	}
	p, ok, err := d.store.FindProjectByPath(absRootFast(st.Cwd))
	if err != nil || !ok || p.IsGitRepo {
		return
	}
	branch, remote := d.git.DefaultBranch(ctx, p.Path), gitremote.WithoutLogin(d.git.RemoteURL(ctx, p.Path))
	saved, changed, err := d.store.UpdateProject(p.ID, func(p *protocol.Project) bool {
		if p.IsGitRepo {
			return false
		}
		p.IsGitRepo, p.RemoteURL = true, remote
		if p.DefaultBranch == "" {
			p.DefaultBranch = branch
		}
		return true
	})
	if err == nil && changed {
		d.broadcastSessionEvent(protocol.MsgProjectUpdateEvent, saved)
	}
}

// baseRefFor is the base branch a request on cwd means: the one it names, else the one of its workspace, or "" for the repository's default.
func (d *Daemon) baseRefFor(cwd, named string) string {
	if named = strings.TrimSpace(named); named != "" {
		return named
	}
	return d.storedBaseRef(cwd)
}

// absRootFast avoids filepath.Abs (and its os.Getwd syscall) when p is already absolute.
func absRootFast(p string) string {
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	return absRoot(p)
}

// isStrictPathAncestor reports whether ancestor is a strict parent directory of child (both clean absolute paths).
func isStrictPathAncestor(ancestor, child string) bool {
	if len(ancestor) >= len(child) || !strings.HasPrefix(child, ancestor) {
		return false
	}
	if ancestor[len(ancestor)-1] == filepath.Separator {
		return true
	}
	return child[len(ancestor)] == filepath.Separator
}

// storedBaseRef returns the base branch recorded on the workspace whose checkout holds cwd, so a merge request without a base targets the workspace's base rather than the repository default (Paseo's resolveBaseRefForCwd prefers the stored base ref the same way).
func (d *Daemon) storedBaseRef(cwd string) string {
	target := absRootFast(cwd)
	if base, ok, err := d.store.ExactActiveWorkspaceBaseBranch(target); err == nil && ok {
		return base
	}
	// Fallback: check normalized roots and strict ancestor workspaces without cloning protocol.Workspace structs.
	var exact string
	var bases map[string]string
	err := d.store.VisitActiveWorkspaceBases(func(wsCwd, base string) bool {
		root := absRootFast(wsCwd)
		if root == target {
			exact = base
			return false
		}
		if isStrictPathAncestor(root, target) {
			if bases == nil {
				bases = make(map[string]string, 2)
			}
			if bases[root] == "" {
				bases[root] = base
			}
		}
		return true
	})
	if err != nil {
		return ""
	}
	if exact != "" {
		return exact
	}
	if len(bases) == 0 {
		return ""
	}
	// Walk up from target, stopping at a .git boundary so a workspace above the checkout's root is ignored.
	for dir := target; ; dir = filepath.Dir(dir) {
		if base := bases[dir]; base != "" {
			return base
		}
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil || filepath.Dir(dir) == dir {
			return ""
		}
	}
}

// syncWorkspaceBranch records a renamed branch on the workspaces whose checkout is cwd.
func (d *Daemon) syncWorkspaceBranch(cwd, branch string) {
	list, err := d.store.ListWorkspaces(true)
	if err != nil {
		return
	}
	target := absRoot(cwd)
	for _, ws := range list {
		if absRoot(ws.Cwd) != target || ws.Branch == branch {
			continue
		}
		saved, ok, err := d.store.UpdateWorkspace(ws.ID, func(cur *protocol.Workspace) bool {
			cur.Branch = branch
			return true
		})
		if err == nil && ok {
			d.broadcastSessionEvent(protocol.MsgWorkspaceUpdateEvent, saved)
		}
	}
}

func (d *Daemon) setWorkspaceBaseBranch(ctx context.Context, req protocol.WorkspaceSetBaseBranchRequest) protocol.WorkspaceSetBaseBranchResponse {
	ws, ok, err := d.store.GetWorkspace(req.WorkspaceID)
	if err != nil || !ok {
		return protocol.WorkspaceSetBaseBranchResponse{Error: "workspace not found"}
	}
	ref := strings.TrimSpace(req.BaseRef)
	if ref == "" {
		return protocol.WorkspaceSetBaseBranchResponse{Error: "base branch is required", Workspace: ws}
	}
	check := d.git.ValidateBranch(ctx, ws.Cwd, ref)
	if check.Error != "" {
		return protocol.WorkspaceSetBaseBranchResponse{Error: check.Error, Workspace: ws}
	}
	if !check.Exists {
		return protocol.WorkspaceSetBaseBranchResponse{Error: "branch not found: " + ref, Workspace: ws}
	}
	saved, err := d.changeWorkspace(ws.ID, func(ws *protocol.Workspace) { ws.BaseBranch = check.ResolvedRef })
	if err != nil {
		return protocol.WorkspaceSetBaseBranchResponse{Error: err.Error(), Workspace: ws}
	}
	return protocol.WorkspaceSetBaseBranchResponse{Accepted: true, BaseRef: saved.BaseBranch, Workspace: saved}
}
