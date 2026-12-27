package protocol

import "cmp"

// SessionAbortRequest is the body of MsgAbortSessionReq. It stops the session together with everything it started: its subagents at every depth and its swarms.
type SessionAbortRequest struct {
	SessionID string `json:"sessionId"`
	// TurnOnly ends just the running turn, as a pause does. An older daemon does nothing else either way.
	TurnOnly bool `json:"turnOnly,omitempty"`
}

const (
	// MsgStopStartedReq is MsgAbortSessionReq on behalf of the session on another host that started this one.
	MsgStopStartedReq  = "session.stop_started.request"
	MsgStopStartedResp = "session.stop_started.response"
)

// StopStartedRequest stops a session as long as it works for StartedBy, a reference to the session (SessionRef).
type StopStartedRequest struct {
	SessionID string `json:"sessionId"`
	StartedBy string `json:"startedBy"`
}

// StopStartedResponse answers it. Left means that the session goes on, because it works for somebody else by now.
type StopStartedResponse struct {
	Left bool `json:"left,omitempty"`
}

// States of a RemoteStop.
const (
	RemoteStopWaiting = "waiting" // the host was not reached yet
	RemoteStopDone    = "stopped"
	RemoteStopLeft    = "left" // somebody else goes on with it there
)

// RemoteStop details a notification row about a subagent on another host, which could not be stopped together with the session it works for.
type RemoteStop struct {
	ServerID  string `json:"serverId"`
	HostName  string `json:"hostName"`
	SessionID string `json:"sessionId"`
	Title     string `json:"title,omitempty"`
	State     string `json:"state"`
}

// Text is the English text of the row, which clients that do not know RemoteStop show.
func (r RemoteStop) Text() string {
	name := cmp.Or(r.Title, r.SessionID)
	switch r.State {
	case RemoteStopWaiting:
		return name + " is still running on " + r.HostName + ". It will be stopped as soon as that computer can be reached."
	case RemoteStopLeft:
		return name + " on " + r.HostName + " was not stopped, because it has been given other work there."
	}
	return name + " on " + r.HostName + " has been stopped."
}
