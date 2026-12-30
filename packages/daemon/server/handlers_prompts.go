//go:build !js

package server

import (
	"context"
	"log"

	"github.com/yldm-ai/kaji/packages/daemon/agents/prompts"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// handlePromptsRPC serves the saved prompt library: list the prompts a workspace can use, edit the daemon's own, render or run one, export and import them as files, and read their history. Edits push MsgPromptsChangedEvent so every client lists the library again.
func (d *Daemon) handlePromptsRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgPromptListReq:
		var req protocol.PromptListRequest
		if err := unmarshalWireJSON(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgPromptListResp, sm.RequestID, nil, err)
			return true
		}
		resp, err := d.listPrompts(req)
		d.sendSessionReply(client, protocol.MsgPromptListResp, sm.RequestID, resp, err)
	case protocol.MsgPromptUpsertReq:
		var req protocol.PromptUpsertRequest
		if err := unmarshalWireJSON(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgPromptUpsertResp, sm.RequestID, nil, err)
			return true
		}
		saved, err := d.prompts.Save(req.Prompt)
		d.sendSessionReply(client, protocol.MsgPromptUpsertResp, sm.RequestID, protocol.PromptUpsertResponse{Prompt: saved}, err)
		if err == nil {
			d.broadcastSessionEvent(protocol.MsgPromptsChangedEvent, struct{}{})
		}
	case protocol.MsgPromptDeleteReq:
		var req protocol.PromptDeleteRequest
		if err := unmarshalWireJSON(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgPromptDeleteResp, sm.RequestID, nil, err)
			return true
		}
		err := d.prompts.Delete(req.Name)
		d.sendSessionReply(client, protocol.MsgPromptDeleteResp, sm.RequestID, rawJSONDeletedTrue, err)
		if err == nil {
			d.broadcastSessionEvent(protocol.MsgPromptsChangedEvent, struct{}{})
		}
	case protocol.MsgPromptOrderReq:
		var req protocol.OrderRequest
		err := unmarshalWireJSON(sm.Data, &req)
		if err == nil {
			err = d.prompts.Order(req.IDs)
		}
		d.sendSessionReply(client, protocol.MsgPromptOrderResp, sm.RequestID, rawJSONOKTrue, err)
		if err == nil {
			d.broadcastSessionEvent(protocol.MsgPromptsChangedEvent, struct{}{})
		}
	case protocol.MsgPromptRenderReq:
		var req protocol.PromptRenderRequest
		if err := unmarshalWireJSON(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgPromptRenderResp, sm.RequestID, nil, err)
			return true
		}
		resp, err := d.prompts.Render(ctx, req)
		// Who can only read gets the text, but does not write into the history that everybody on this host has.
		if err == nil && req.Keep && client.permissions().allowsInbound(protocol.MsgPromptRunReq) {
			d.keepPromptUse(protocol.PromptUse{Prompt: req.Name, Scope: resp.Scope, SessionID: req.SessionID, WorkspaceID: req.WorkspaceID, Fields: req.Fields})
		}
		d.sendSessionReply(client, protocol.MsgPromptRenderResp, sm.RequestID, resp, err)
	case protocol.MsgPromptRunReq:
		var req protocol.PromptRunRequest
		if err := unmarshalWireJSON(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgPromptRunResp, sm.RequestID, nil, err)
			return true
		}
		resp, err := d.prompts.Run(ctx, req, prompts.RunOptions{})
		if err == nil {
			d.keepPromptUse(protocol.PromptUse{Prompt: req.Name, Scope: resp.Scope, SessionID: resp.Session.ID, WorkspaceID: resp.Session.WorkspaceID, Fields: req.Fields})
		}
		d.sendSessionReply(client, protocol.MsgPromptRunResp, sm.RequestID, resp, err)
		d.wakeOnUserInput(resp.Session, err, resp.Text)
	case protocol.MsgPromptExportReq:
		var req protocol.PromptExportRequest
		if err := unmarshalWireJSON(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgPromptExportResp, sm.RequestID, nil, err)
			return true
		}
		file, err := d.prompts.Export(req)
		d.sendSessionReply(client, protocol.MsgPromptExportResp, sm.RequestID, file, err)
	case protocol.MsgPromptImportReq:
		var req protocol.PromptImportRequest
		if err := unmarshalWireJSON(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgPromptImportResp, sm.RequestID, nil, err)
			return true
		}
		resp, err := d.prompts.Import(req)
		d.sendSessionReply(client, protocol.MsgPromptImportResp, sm.RequestID, resp, err)
		if len(resp.Prompts) > 0 {
			d.broadcastSessionEvent(protocol.MsgPromptsChangedEvent, struct{}{})
		}
	case protocol.MsgPromptUsesReq:
		var req protocol.PromptUsesRequest
		if err := unmarshalWireJSON(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgPromptUsesResp, sm.RequestID, nil, err)
			return true
		}
		uses, err := d.prompts.Uses(req)
		d.sendSessionReply(client, protocol.MsgPromptUsesResp, sm.RequestID, protocol.PromptUsesResponse{Uses: uses}, err)
	case protocol.MsgPromptUsesForgetReq:
		var req protocol.PromptUsesForgetRequest
		if err := unmarshalWireJSON(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgPromptUsesForgetResp, sm.RequestID, nil, err)
			return true
		}
		err := d.prompts.ForgetUses(req.Name, req.ID)
		d.sendSessionReply(client, protocol.MsgPromptUsesForgetResp, sm.RequestID, rawJSONOKTrue, err)
	default:
		return false
	}
	return true
}

// keepPromptUse adds u to the history of its prompt. The prompt was used by then, so a history that cannot be written is not its failure.
func (d *Daemon) keepPromptUse(u protocol.PromptUse) {
	if err := d.prompts.KeepUse(u); err != nil {
		log.Printf("history of prompt %s: %v", u.Prompt, err)
	}
}

// listPrompts lists the prompts of req's workspace, or the daemon's and built-in ones without one.
func (d *Daemon) listPrompts(req protocol.PromptListRequest) (protocol.PromptListResponse, error) {
	ws, err := d.prompts.Workspace(req.WorkspaceID)
	if err != nil {
		return protocol.PromptListResponse{}, err
	}
	list, repoErr, err := d.prompts.List(ws)
	if err != nil {
		return protocol.PromptListResponse{}, err
	}
	resp := protocol.PromptListResponse{Prompts: list}
	if repoErr != nil {
		resp.RepoError = repoErr.Error()
	}
	return resp, nil
}
