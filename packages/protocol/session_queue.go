package protocol

const (
	MsgSessionQueueRemoveReq   = "session.queue.remove.request"
	MsgSessionQueueRemoveResp  = "session.queue.remove.response"
	MsgSessionQueueReorderReq  = "session.queue.reorder.request"
	MsgSessionQueueReorderResp = "session.queue.reorder.response"
	MsgSessionQueueSendNowReq  = "session.queue.send_now.request"
	MsgSessionQueueSendNowResp = "session.queue.send_now.response"

	// Mid-Turn Session Steer (e.g. Codex turn/steer)
	MsgSessionSteerReq  = "session.steer.request"
	MsgSessionSteerResp = "session.steer.response"
)

type QueueRemoveRequest struct {
	SessionID string `json:"sessionId"`
	MessageID string `json:"messageId"`
}

type QueueReorderRequest struct {
	// ExpectedIDs rejects stale edits when supplied. Older clients may still submit a partial order.
	ExpectedIDs []string `json:"expectedIds,omitempty"`
	SessionID   string   `json:"sessionId"`
	MessageIDs  []string `json:"messageIds"`
}

type QueueSendNowRequest struct {
	SessionID string `json:"sessionId"`
	MessageID string `json:"messageId"`
}

type SteerSessionRequest struct {
	SessionID string `json:"sessionId"`
	Text      string `json:"text"`
	// ClientMessageID makes the steer idempotent, as SendSessionMessageRequest's does, on daemons with ServerFeatures.IdempotentSteer; a steer and a message with the same ID and text are one message.
	ClientMessageID string `json:"clientMessageId,omitempty"`
}
