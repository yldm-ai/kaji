//go:build !js

package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// handleWorkspaceStatusRPC serves the workspace status comment (Orca worktree checkpoints) and the board column.
func (d *Daemon) handleWorkspaceStatusRPC(client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgWorkspaceStatusSetReq:
		var req protocol.WorkspaceStatusRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgWorkspaceStatusSetResp, sm.RequestID, nil, err)
			return true
		}
		ws, err := d.setWorkspaceStatus(req)
		d.sendSessionReply(client, protocol.MsgWorkspaceStatusSetResp, sm.RequestID, ws, err)
		return true

	case protocol.MsgWorkspaceBoardStatusReq:
		var req protocol.WorkspaceBoardStatusRequest
		if err := unmarshalWireJSON(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgWorkspaceBoardStatusResp, sm.RequestID, nil, err)
			return true
		}
		switch req.Status {
		case protocol.BoardTodo, protocol.BoardInProgress, protocol.BoardInReview, protocol.BoardDone:
		default:
			req.Status = protocol.BoardInProgress
		}
		saved, err := d.changeWorkspace(req.WorkspaceID, func(ws *protocol.Workspace) { ws.BoardStatus = req.Status })
		d.sendSessionReply(client, protocol.MsgWorkspaceBoardStatusResp, sm.RequestID, saved, err)
		return true
	}
	return false
}

// setWorkspaceStatus applies a status comment and board column patch to an active workspace and broadcasts the result. CommentUpdatedAt moves only when the comment text changes.
func (d *Daemon) setWorkspaceStatus(req protocol.WorkspaceStatusRequest) (protocol.Workspace, error) {
	if req.Comment == nil && req.BoardStatus == nil {
		return protocol.Workspace{}, errors.New("comment or boardStatus is required")
	}
	ws, err := d.requireActiveWorkspace(req.WorkspaceID)
	if err != nil {
		return protocol.Workspace{}, err
	}
	if req.BoardStatus != nil {
		if !protocol.ValidBoardStatus(*req.BoardStatus) {
			return ws, fmt.Errorf("invalid board status %q (todo, in_progress, in_review or done)", *req.BoardStatus)
		}
	}
	comment := ""
	if req.Comment != nil {
		if comment, err = protocol.NormalizeWorkspaceComment(*req.Comment); err != nil {
			return ws, err
		}
	}
	return d.changeWorkspace(ws.ID, func(ws *protocol.Workspace) {
		if req.BoardStatus != nil {
			ws.BoardStatus = *req.BoardStatus
		}
		if req.Comment != nil && comment != ws.Comment {
			ws.Comment = comment
			ws.CommentUpdatedAt = nil
			if comment != "" {
				now := time.Now().UTC()
				ws.CommentUpdatedAt = &now
			}
		}
	})
}

// workspaceCreator is the surface a workspace created over this connection is recorded as.
func workspaceCreator(client *wsClient) protocol.WorkspaceProvenance {
	platform := ""
	if info := client.meta.clientInfo; info != nil {
		platform = info.Platform
	}
	return protocol.WorkspaceCreatorFor(client.clientType, platform)
}

// maxWorkspaceNesting bounds the parent chain walked while validating a parent, so a corrupt chain cannot loop.
const maxWorkspaceNesting = 64

// validateWorkspaceParent checks that parentID may hold workspace wsID ("" for a workspace not created yet): the parent exists, is not archived, belongs to projectID, and wsID is not among its ancestors.
func validateWorkspaceParent(get func(id string) (protocol.Workspace, bool, error), wsID, parentID, projectID string) error {
	parent, ok, err := get(parentID)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("parent workspace not found: %s", parentID)
	}
	if parent.Archived {
		return fmt.Errorf("parent workspace %s is archived", parentID)
	}
	if parent.ProjectID != projectID {
		return fmt.Errorf("parent workspace %s belongs to another project", parentID)
	}
	id := parentID
	for depth := 0; id != ""; depth++ {
		if wsID != "" && id == wsID {
			return fmt.Errorf("workspace %s cannot be nested under its own descendant %s", wsID, parentID)
		}
		if depth >= maxWorkspaceNesting {
			return fmt.Errorf("parent workspace %s is nested too deeply", parentID)
		}
		w, ok, err := get(id)
		if err != nil {
			return err
		}
		if !ok {
			return nil
		}
		id = w.ParentWorkspaceID
	}
	return nil
}

// changeWorkspace changes the latest saved record of a workspace and announces it, so that changes of different fields made at the same time all last. change runs under the store lock and must not call the store.
func (d *Daemon) changeWorkspace(id string, change func(ws *protocol.Workspace)) (protocol.Workspace, error) {
	saved, ok, err := d.store.UpdateWorkspace(id, func(ws *protocol.Workspace) bool {
		change(ws)
		return true
	})
	if err != nil {
		return saved, err
	}
	if !ok {
		return saved, fmt.Errorf("workspace %q not found", id)
	}
	d.broadcastSessionEvent(protocol.MsgWorkspaceUpdateEvent, saved)
	return saved, nil
}
