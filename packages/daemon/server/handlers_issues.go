//go:build !js

package server

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// handleIssuesRPC lists the issues of a forge, Linear and Jira.
func (d *Daemon) handleIssuesRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgForgeIssueListReq:
		var req protocol.ForgeIssueListRequest
		if err := unmarshalWireJSON(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgForgeIssueListResp, sm.RequestID, nil, err)
			return true
		}
		issues, err := d.git.ListForgeIssues(ctx, req.Cwd, req.State, req.Limit)
		d.sendSessionReply(client, protocol.MsgForgeIssueListResp, sm.RequestID, issues, err)
		return true

	case protocol.MsgLinearIssueListReq:
		var req struct {
			State string `json:"state"`
			Limit int    `json:"limit"`
		}
		_ = unmarshalWireJSON(sm.Data, &req)
		issues, err := d.git.ListLinearIssues(ctx, req.State, req.Limit)
		d.sendSessionReply(client, protocol.MsgLinearIssueListResp, sm.RequestID, issues, err)
		return true

	case protocol.MsgJiraIssueListReq:
		var req struct {
			State string `json:"state"`
			Limit int    `json:"limit"`
		}
		_ = unmarshalWireJSON(sm.Data, &req)
		issues, err := d.git.ListJiraIssues(ctx, req.State, req.Limit)
		d.sendSessionReply(client, protocol.MsgJiraIssueListResp, sm.RequestID, issues, err)
		return true
	}
	return false
}
