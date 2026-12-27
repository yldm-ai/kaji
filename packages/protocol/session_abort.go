package protocol

// SessionAbortRequest is the body of MsgAbortSessionReq. It stops the session together with everything it started: its subagents at every depth and its swarms.
type SessionAbortRequest struct {
	SessionID string `json:"sessionId"`
	// TurnOnly ends just the running turn, as a pause does. An older daemon does nothing else either way.
	TurnOnly bool `json:"turnOnly,omitempty"`
}
