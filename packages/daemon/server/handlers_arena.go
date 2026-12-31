//go:build !js

package server

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/daemon/repo/git"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func (d *Daemon) handleArenaLaunch(ctx context.Context, req protocol.ArenaLaunchRequest) (protocol.ArenaLaunchResponse, error) {
	prompt := strings.TrimSpace(req.Prompt)
	if prompt == "" {
		return protocol.ArenaLaunchResponse{}, arenaRefused(protocol.CheckoutErrInvalidRequest, "arena prompt is required")
	}
	if len(req.Slots) == 0 {
		return protocol.ArenaLaunchResponse{}, arenaRefused(protocol.CheckoutErrInvalidRequest, "at least one session slot is required")
	}

	baseCwd := strings.TrimSpace(req.Cwd)
	baseBranch := strings.TrimSpace(req.BaseBranch)
	projectID := ""
	baseTitle := strings.TrimSpace(req.Title)

	if req.BaseWorkspaceID != "" {
		if baseWS, ok, _ := d.store.GetWorkspace(req.BaseWorkspaceID); ok {
			if baseCwd == "" {
				if baseWS.OriginalWorkDir != "" {
					baseCwd = baseWS.OriginalWorkDir
				} else {
					baseCwd = baseWS.Cwd
				}
			}
			if baseBranch == "" {
				baseBranch = baseWS.BaseBranch
			}
			projectID = baseWS.ProjectID
			if baseTitle == "" {
				baseTitle = baseWS.Title
			}
		}
	}
	if baseCwd == "" {
		if req.BaseWorkspaceID != "" {
			return protocol.ArenaLaunchResponse{}, arenaRefused(protocol.CheckoutErrWorkspaceGone, "base workspace %q not found", req.BaseWorkspaceID)
		}
		return protocol.ArenaLaunchResponse{}, arenaRefused(protocol.CheckoutErrInvalidRequest, "base workspace or cwd is required")
	}
	if baseTitle == "" {
		baseTitle = filepath.Base(baseCwd)
	}
	// The lanes branch off the project's checkout, or off baseCwd, which becomes a project of its own.
	repo := baseCwd
	if proj, ok, _ := d.store.GetProject(projectID); ok {
		repo = proj.Path
	}
	if !d.git.IsGitRepo(ctx, repo) {
		return protocol.ArenaLaunchResponse{}, arenaRefused(protocol.CheckoutErrNotGitRepo, "%s is not a Git repository, and an arena gives each session its own worktree", repo)
	}
	if baseBranch == "" {
		baseBranch = d.git.BaseBranch(ctx, baseCwd)
	}
	// Checked before any lane exists: a lane without a session could not be started with a corrected provider under the same key.
	for i, slot := range req.Slots {
		slot.Provider = strings.TrimSpace(slot.Provider)
		if slot.Provider == "" {
			return protocol.ArenaLaunchResponse{}, arenaRefused(protocol.CheckoutErrInvalidRequest, "arena lane %d: provider required", i+1)
		}
		if _, ok := d.providers().Get(slot.Provider); !ok {
			return protocol.ArenaLaunchResponse{}, arenaRefused(protocol.CheckoutErrUnknownProvider, "arena lane %d: unknown provider %q", i+1, slot.Provider)
		}
	}

	key := strings.TrimSpace(req.IdempotencyKey)
	keyed := key != ""
	if keyed {
		if _, err := protocol.NormalizeIdempotencyKey(key); err != nil {
			return protocol.ArenaLaunchResponse{}, arenaRefused(protocol.CheckoutErrInvalidRequest, "%v", err)
		}
	} else {
		key = uuid.NewString()
	}
	groupID := "arena-" + digestJSON(key)[:16]
	var failures []protocol.ArenaLaneFailure
	lanes := make([]protocol.ArenaLane, 0, len(req.Slots))

	for i, slot := range req.Slots {
		prov := strings.TrimSpace(slot.Provider)
		label := strings.TrimSpace(slot.Label)
		if label == "" {
			if slot.Model != "" {
				label = fmt.Sprintf("%s (%s)", prov, slot.Model)
			} else {
				label = fmt.Sprintf("%s #%d", prov, i+1)
			}
		}
		branch := fmt.Sprintf("arena/%s-%d", groupID[len("arena-"):], i+1)

		lane := protocol.CreateWorkspaceRequest{
			IdempotencyKey: fmt.Sprintf("%s-%d", groupID, i+1),
			ProjectID:      projectID,
			Cwd:            baseCwd,
			Title:          fmt.Sprintf("%s · %s", baseTitle, label),
			CreateWorktree: true,
			BranchName:     branch,
			BaseBranch:     baseBranch,
			InitialSession: &protocol.SessionConfig{
				Rules:          req.Rules,
				Provider:       prov,
				Model:          slot.Model,
				Mode:           slot.Mode,
				ThinkingOption: slot.ThinkingOption,
				Title:          label,
			},
			InitialPrompt: prompt, InitialAttachments: req.Attachments,
		}
		// What the base workspace adds may change before a rerun: it can be renamed, or opened only after a launch from its folder.
		asked := lane
		asked.ProjectID, asked.Title, asked.BaseBranch = "", strings.TrimSpace(req.Title), strings.TrimSpace(req.BaseBranch)
		laneResp, err := d.createGroupedWorkspace(ctx, nil, lane, asked, groupID)
		if conflict := (creationKeyConflictError{}); errors.As(err, &conflict) {
			return protocol.ArenaLaunchResponse{}, arenaRefused(protocol.CheckoutErrInvalidRequest, "the idempotency key %s belongs to an arena that was launched with another prompt, folder or set of sessions: use another key", key)
		}
		if err != nil {
			if !keyed {
				return protocol.ArenaLaunchResponse{}, fmt.Errorf("arena lane %d (%s): %w", i+1, label, err)
			}
			final := laneResp.Creation != nil && laneResp.Creation.OutcomeUnknown
			failures = append(failures, protocol.ArenaLaneFailure{Index: i, Label: label, Error: err.Error(), Final: final})
			continue
		}
		// Replays must not roll back a rename, an archive or the session's live state.
		ws, ok, lookupErr := d.store.GetWorkspace(laneResp.Workspace.ID)
		if lookupErr != nil {
			return protocol.ArenaLaunchResponse{}, lookupErr
		}
		if !ok {
			failures = append(failures, protocol.ArenaLaneFailure{Index: i, Label: label, Error: "created workspace is no longer available", Final: true})
			continue
		}
		if laneResp.Session != nil {
			if live, ok := d.sessions.Get(laneResp.Session.ID); ok {
				laneResp.Session = &live
			}
		}
		if ws, err = d.setArenaCheck(ws, req.Check, laneResp.Session); err != nil {
			return protocol.ArenaLaunchResponse{}, err
		}
		lanes = append(lanes, protocol.ArenaLane{
			Workspace: ws,
			Session:   laneResp.Session,
		})
	}

	return protocol.ArenaLaunchResponse{
		GroupID: groupID,
		Prompt:  prompt,
		Lanes:   lanes, Failures: failures,
	}, nil
}

// arenaRefused is a refusal with the code by which an app says it in its user's language.
func arenaRefused(code protocol.CheckoutErrorCode, format string, args ...any) error {
	return git.NewCheckoutError(code, fmt.Sprintf(format, args...))
}

func (d *Daemon) handleArenaAdopt(ctx context.Context, req protocol.ArenaAdoptRequest) (protocol.ArenaAdoptResponse, error) {
	winner, ok, err := d.store.GetWorkspace(req.WinnerWorkspaceID)
	if err != nil || !ok {
		if err == nil {
			err = arenaRefused(protocol.CheckoutErrWorkspaceGone, "winner workspace %q not found", req.WinnerWorkspaceID)
		}
		return protocol.ArenaAdoptResponse{}, err
	}

	targetCwd := winner.OriginalWorkDir
	if targetCwd == "" && winner.ProjectID != "" {
		if proj, ok, _ := d.store.GetProject(winner.ProjectID); ok {
			targetCwd = proj.Path
		}
	}
	resp := protocol.ArenaAdoptResponse{
		WinnerWorkspaceID: winner.ID,
		MergedBranch:      winner.Branch,
		TargetCwd:         targetCwd,
	}

	// If this is a real git worktree with an original repository root, merge the winning branch back.
	if winner.Kind == protocol.WorkspaceKindWorktree && targetCwd != "" && winner.Branch != "" {
		if !isDir(winner.Cwd) {
			return protocol.ArenaAdoptResponse{}, arenaRefused(protocol.CheckoutErrFolderGone, "%s has no folder any more, %s is gone: recreate it with kaji workspace restore %s first", winner.Title, winner.Cwd, winner.ID)
		}
		// Merging takes commits only, and archiving the other lanes leaves nothing to compare with.
		dirty, err := d.git.WorktreeDirty(ctx, winner.Cwd, targetCwd)
		if err != nil {
			return protocol.ArenaAdoptResponse{}, err
		}
		if dirty {
			return protocol.ArenaAdoptResponse{}, arenaRefused(protocol.CheckoutErrUncommitted, "%s has uncommitted changes, which would not be merged: commit them first", winner.Title)
		}
		// The session may have switched to a branch of its own or renamed the lane's, so the branch to merge is the one checked out.
		branch := d.git.CurrentBranch(ctx, winner.Cwd)
		if branch == "" {
			return protocol.ArenaAdoptResponse{}, arenaRefused(protocol.CheckoutErrNoBranch, "%s has no branch checked out in %s: check out the one to merge first", winner.Title, winner.Cwd)
		}
		if branch != winner.Branch && d.git.LocalBranchExists(ctx, targetCwd, winner.Branch) && !d.git.IsAncestor(ctx, targetCwd, "refs/heads/"+winner.Branch, "refs/heads/"+branch) {
			return protocol.ArenaAdoptResponse{}, arenaRefused(protocol.CheckoutErrBranchBehind, "%s has %s checked out, which lacks commits of its branch %s: merge one into the other first", winner.Title, branch, winner.Branch)
		}
		if d.git.IsAncestor(ctx, targetCwd, "refs/heads/"+branch, "HEAD") {
			// A lane that only took over newer commits of the target has left its start as well.
			if winner.ArenaStart == "" || d.git.BranchCommit(ctx, targetCwd, branch) == winner.ArenaStart || !d.git.HasOwnWork(ctx, winner.Cwd) {
				return protocol.ArenaAdoptResponse{}, arenaRefused(protocol.CheckoutErrNothingToMerge, "%s has nothing to merge: %s has no commit that %s lacks", winner.Title, branch, targetCwd)
			}
			if d.git.CurrentBranch(ctx, targetCwd) == "" {
				return protocol.ArenaAdoptResponse{}, arenaRefused(protocol.CheckoutErrNoTargetBranch, "%s has %s merged into a commit, but no branch checked out that would keep it: check out the one to merge into first", targetCwd, branch)
			}
			// Merged before, by an adoption that kept the other lanes or by hand: the rest of the adoption is still to do.
			resp.Message = fmt.Sprintf("%s was already merged into %s", branch, filepath.Base(targetCwd))
		} else {
			if _, err := d.git.MergeBranch(ctx, targetCwd, branch); err != nil {
				return protocol.ArenaAdoptResponse{}, fmt.Errorf("merge winning branch %q into %s: %w", branch, targetCwd, err)
			}
			resp.Message = fmt.Sprintf("Merged %s into %s", branch, filepath.Base(targetCwd))
		}
		resp.MergedBranch = branch
	} else {
		resp.Message = fmt.Sprintf("Adopted %s as winner", winner.Title)
	}

	// The merge stands whatever happens from here on, so every step that fails is told with it.
	var problems []string
	if _, err := d.changeWorkspace(winner.ID, func(ws *protocol.Workspace) { ws.BoardStatus = protocol.BoardDone }); err != nil {
		problems = append(problems, fmt.Sprintf("it could not be marked as done: %v", err))
	}
	if err := d.recordArena(winner); err != nil {
		d.logger().Warn("arena result not recorded", "arena", winner.ArenaGroupID, "err", err)
	}

	// Optionally archive competing workspaces in the same Arena group.
	if req.ArchiveLosers && winner.ArenaGroupID != "" {
		all, err := d.store.ListWorkspaces(false)
		if err != nil {
			problems = append(problems, fmt.Sprintf("the other workspaces could not be archived: %v", err))
		}
		for _, other := range all {
			if other.ID != winner.ID && other.ArenaGroupID == winner.ArenaGroupID && !other.Archived {
				saved, err := d.archiveWorkspace(other, false, false)
				if err != nil {
					problems = append(problems, fmt.Sprintf("%q could not be archived: %v", other.Title, err))
					continue
				}
				resp.ArchivedIDs = append(resp.ArchivedIDs, saved.ID)
			}
		}
	}

	if len(problems) > 0 {
		return resp, arenaRefused(protocol.CheckoutErrNotSettled, "%s, but %s", resp.Message, strings.Join(problems, "; "))
	}
	return resp, nil
}

// handleArenaRPC launches an arena, several sessions with one prompt in a worktree each, and adopts its winner.
func (d *Daemon) handleArenaRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgArenaLaunchReq:
		var req protocol.ArenaLaunchRequest
		if err := unmarshalWireJSON(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgArenaLaunchResp, sm.RequestID, nil, err)
			return true
		}
		check, err := normalizeArenaCheck(client, req.Check)
		if err != nil {
			d.sendSessionReply(client, protocol.MsgArenaLaunchResp, sm.RequestID, nil, err)
			return true
		}
		req.Check = check
		resp, err := d.handleArenaLaunch(ctx, req)
		d.sendSessionReply(client, protocol.MsgArenaLaunchResp, sm.RequestID, resp, err)
		return true

	case protocol.MsgArenaAdoptReq:
		var req protocol.ArenaAdoptRequest
		if err := unmarshalWireJSON(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgArenaAdoptResp, sm.RequestID, nil, err)
			return true
		}
		resp, err := d.handleArenaAdopt(ctx, req)
		d.sendSessionReply(client, protocol.MsgArenaAdoptResp, sm.RequestID, resp, err)
		return true
	}
	return false
}
