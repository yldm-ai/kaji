//go:build !js

package server

import (
	"slices"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// handleSessionQueueRPC serves what the user gives a session that is at work: queued messages, answers to its questions and steering.
func (d *Daemon) handleSessionQueueRPC(client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgSessionQueueRemoveReq:
		var req protocol.QueueRemoveRequest
		_ = unmarshalWireJSON(sm.Data, &req)
		before, _ := d.sessions.Get(req.SessionID)
		ag, err := d.sessions.RemoveQueuedMessage(req.SessionID, req.MessageID)
		if ship := ag.Labels[protocol.LabelShip]; err == nil && ship != "" && slices.ContainsFunc(before.QueuedMessages, func(q protocol.QueuedMessage) bool { return q.ID == req.MessageID && q.ClientMessageID == ship }) {
			// Its turn never comes, so nothing else would end the ship.
			ag, err = d.sessions.Update(protocol.UpdateSessionRequest{SessionID: ag.ID, Labels: map[string]string{protocol.LabelShip: ""}})
		}
		d.sendSessionReply(client, protocol.MsgSessionQueueRemoveResp, sm.RequestID, ag, err)
		return true

	case protocol.MsgSessionQueueReorderReq:
		var req protocol.QueueReorderRequest
		_ = unmarshalWireJSON(sm.Data, &req)
		ag, err := d.sessions.ReorderQueue(req)
		d.sendSessionReply(client, protocol.MsgSessionQueueReorderResp, sm.RequestID, ag, err)
		return true

	case protocol.MsgSessionQueueSendNowReq:
		var req protocol.QueueSendNowRequest
		_ = unmarshalWireJSON(sm.Data, &req)
		ag, err := d.sessions.PromoteQueuedMessageNow(req.SessionID, req.MessageID)
		d.sendSessionReply(client, protocol.MsgSessionQueueSendNowResp, sm.RequestID, ag, err)
		return true

	case protocol.MsgSessionQuestionAnswerReq:
		var req protocol.QuestionAnswerRequest
		_ = unmarshalWireJSON(sm.Data, &req)
		req, err := d.saveQuestionAttachments(req)
		if err == nil {
			done := d.recordAccess(client.actor(), d.questionEntry(req))
			err = d.sessions.ResolveQuestion(req)
			done(err)
		}
		d.sendSessionReply(client, protocol.MsgSessionQuestionAnswerResp, sm.RequestID, rawJSONOKTrue, err)
		return true

	case protocol.MsgSessionSteerReq:
		var req protocol.SteerSessionRequest
		if err := unmarshalWireJSON(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgSessionSteerResp, sm.RequestID, nil, err)
			return true
		}
		ag, err := d.sessions.Steer(req)
		d.sendSessionReply(client, protocol.MsgSessionSteerResp, sm.RequestID, ag, err)
		d.wakeOnUserInput(ag, err, req.Text)
		return true
	}
	return false
}
