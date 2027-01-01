//go:build !js

package server

import (
	"github.com/yldm-ai/kaji/packages/daemon/automation/workflows"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// handleWorkflowsRPC serves the workflows, their runs and the decisions that runs wait for.
func (d *Daemon) handleWorkflowsRPC(client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgWorkflowListReq:
		list, err := d.workflows.List()
		d.sendSessionReply(client, protocol.MsgWorkflowListResp, sm.RequestID, list, err)
		return true

	case protocol.MsgWorkflowSaveReq:
		var req protocol.WorkflowSpec
		if err := unmarshalWireJSON(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgWorkflowSaveResp, sm.RequestID, nil, err)
			return true
		}
		saved, err := d.workflows.Save(req)
		d.sendSessionReply(client, protocol.MsgWorkflowSaveResp, sm.RequestID, saved, err)
		return true

	case protocol.MsgWorkflowDeleteReq:
		var req struct {
			ID string `json:"id"`
		}
		_ = unmarshalWireJSON(sm.Data, &req)
		err := d.workflows.Delete(req.ID)
		d.sendSessionReply(client, protocol.MsgWorkflowDeleteResp, sm.RequestID, rawJSONDeletedTrue, err)
		return true

	case protocol.MsgWorkflowRunReq:
		var req struct {
			WorkflowID string            `json:"workflowId"`
			Cwd        string            `json:"cwd"`
			Variables  map[string]string `json:"variables"`
		}
		_ = unmarshalWireJSON(sm.Data, &req)
		if d.restartHeld() {
			// A run started now would be cut short by the restart the hold prepares.
			d.sendSessionReply(client, protocol.MsgWorkflowRunResp, sm.RequestID, protocol.WorkflowRun{}, errRestartHold)
			return true
		}
		run, err := d.workflows.Run(req.WorkflowID, req.Cwd, req.Variables)
		d.sendSessionReply(client, protocol.MsgWorkflowRunResp, sm.RequestID, run, err)
		return true

	case protocol.MsgWorkflowRunsReq:
		var req struct {
			WorkflowID string `json:"workflowId"`
			Limit      int    `json:"limit"`
		}
		_ = unmarshalWireJSON(sm.Data, &req)
		runs, err := d.workflows.ListRuns(req.WorkflowID, req.Limit)
		d.sendSessionReply(client, protocol.MsgWorkflowRunsResp, sm.RequestID, workflows.ForList(runs), err)
		return true

	case protocol.MsgWorkflowCancelReq:
		var req struct {
			RunID string `json:"runId"`
		}
		_ = unmarshalWireJSON(sm.Data, &req)
		err := d.workflows.Cancel(req.RunID)
		d.sendSessionReply(client, protocol.MsgWorkflowCancelResp, sm.RequestID, rawJSONCanceledTrue, err)
		return true

	case protocol.MsgWorkflowGateResolveReq:
		var req protocol.WorkflowGateResolveRequest
		_ = unmarshalWireJSON(sm.Data, &req)
		actor := client.actor()
		actorText := actor.Text()
		if actorText == "" {
			actorText = req.Actor
		}
		err := d.workflows.ResolveGateWithNote(req.RunID, req.Choice, req.Note, actorText)
		d.recordAccess(actor, protocol.AccessLogEntry{
			Action:  protocol.AccessAnswered,
			Target:  req.RunID,
			Subject: joinSubject("workflow gate", req.Choice),
		})(err)
		d.sendSessionReply(client, protocol.MsgWorkflowGateResolveResp, sm.RequestID, rawJSONResolvedTrue, err)
		return true
	}
	return false
}
