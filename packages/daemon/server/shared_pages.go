//go:build !js

package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"

	"github.com/yldm-ai/kaji/packages/daemon/internal/realpath"
	"github.com/yldm-ai/kaji/packages/daemon/sharedpages"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// handleSharedPagesRPC serves the shared pages. Agents have no tool that leads here: a page becomes public because a person pressed for it.
func (d *Daemon) handleSharedPagesRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	serve := func(respType string, req any, run func() (any, error)) {
		if err := json.Unmarshal(sm.Data, req); err != nil {
			d.sendSessionReply(client, respType, sm.RequestID, nil, err)
			return
		}
		data, err := run()
		d.sendSessionReply(client, respType, sm.RequestID, data, err)
	}
	// A failed request may have changed the server all the same, as when its answer was lost.
	changing := func(run func() (any, error)) func() (any, error) {
		return func() (any, error) {
			defer d.broadcastSessionEvent(protocol.MsgSharedPagesChangedEvent, struct{}{})
			return run()
		}
	}
	switch sm.Type {
	case protocol.MsgSharedPageListReq:
		serve(protocol.MsgSharedPageListResp, &struct{}{}, func() (any, error) { return d.sharedPages.List(ctx) })
	case protocol.MsgSharedPageServerReq:
		var req protocol.SharedPageServerRequest
		serve(protocol.MsgSharedPageServerResp, &req, changing(func() (any, error) { return struct{}{}, d.sharedPages.SetServer(ctx, req) }))
	case protocol.MsgSharedPagePrepareReq:
		var req protocol.SharedPagePrepareRequest
		serve(protocol.MsgSharedPagePrepareResp, &req, func() (any, error) {
			v, err := d.visualToShare(req.SessionID, req.VisualID)
			if err != nil {
				return nil, err
			}
			return d.sharedPages.Prepare(v), nil
		})
	case protocol.MsgSharedPageShareReq:
		var req protocol.SharedPageShareRequest
		serve(protocol.MsgSharedPageShareResp, &req, changing(func() (any, error) {
			v, err := d.visualToShare(req.SessionID, req.VisualID)
			if err != nil {
				return nil, err
			}
			page, err := d.sharedPages.Share(ctx, v, req)
			if err == nil {
				d.logger().Info("visual shared", "session", req.SessionID, "visual", req.VisualID, "update", req.Update != "", "until", page.ExpiresAt)
			}
			return page, err
		}))
	case protocol.MsgSharedPageChangeReq:
		var req protocol.SharedPageChangeRequest
		serve(protocol.MsgSharedPageChangeResp, &req, changing(func() (any, error) { return d.sharedPages.Change(ctx, req) }))
	case protocol.MsgSharedPageStopReq:
		var req protocol.SharedPageStopRequest
		serve(protocol.MsgSharedPageStopResp, &req, changing(func() (any, error) { return d.sharedPages.Stop(ctx, req.ID) }))
	default:
		return false
	}
	return true
}

// visualToShare reads a visual that a session's chat shows.
func (d *Daemon) visualToShare(sessionID, visualID string) (sharedpages.Visual, error) {
	row, err := d.sessions.ShownVisual(sessionID, visualID)
	if err != nil {
		return sharedpages.Visual{}, err
	}
	snap, ok := d.sessions.Get(sessionID)
	if !ok {
		return sharedpages.Visual{}, fmt.Errorf("there is no session %q", sessionID)
	}
	root := snap.Cwd
	if ws, ok, err := d.store.GetWorkspace(snap.WorkspaceID); err != nil {
		return sharedpages.Visual{}, err
	} else if ok {
		root = ws.Cwd
	}
	page, err := realpath.ReadIn(root, filepath.FromSlash(protocol.VisualPath(visualID)))
	if errors.Is(err, fs.ErrNotExist) {
		return sharedpages.Visual{}, errors.New("the file of this visual is gone")
	}
	if err != nil {
		return sharedpages.Visual{}, err
	}
	return sharedpages.Visual{SessionID: sessionID, ID: visualID, Title: row.Item.Title, Page: string(page), Redact: d.secretRedactor(snap.WorkspaceID).Redact}, nil
}
