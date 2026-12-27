package protocol

import (
	"cmp"
	"errors"
)

// Why a call to a connected host cannot get there before the user changes the list of hosts.
var (
	ErrHostNotFound = errors.New("not found")
	ErrHostDisabled = errors.New("is disabled")
)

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

// States of a RemoteStop in TimelineItem.RemoteRuns.
const (
	RemoteStopOff     = "off"     // the user turned its link off, and the stop waits until that is on again
	RemoteStopRefused = "refused" // the host does not let this one stop it; nothing more is tried
	RemoteStopGone    = "gone"    // the host is no longer among the connected ones; nothing more is tried
)

// RemoteStop details a notification row about a subagent on another host, which could not be stopped together with the session it works for.
type RemoteStop struct {
	ServerID  string `json:"serverId"`
	HostName  string `json:"hostName"`
	SessionID string `json:"sessionId"`
	Title     string `json:"title,omitempty"`
	State     string `json:"state"`
}

// GoesOn reports whether the subagent may run on although nobody took it over.
func (r RemoteStop) GoesOn() bool { return r.State != RemoteStopDone && r.State != RemoteStopLeft }

// SubagentStop returns the RemoteStop that the row details, nil for any other row.
func (t *TimelineItem) SubagentStop() *RemoteStop { return cmp.Or(t.RemoteStop, t.RemoteRuns) }

// Text is the English text of the row, which clients that do not know RemoteStop show.
func (r RemoteStop) Text() string {
	name := cmp.Or(r.Title, r.SessionID)
	switch r.State {
	case RemoteStopWaiting:
		return name + " is still running on " + r.HostName + ". It will be stopped as soon as that computer can be reached."
	case RemoteStopLeft:
		return name + " on " + r.HostName + " was not stopped, because it has been given other work there."
	case RemoteStopOff:
		return name + " is still running on " + r.HostName + ". It will be stopped once the connection to that computer is turned on again."
	case RemoteStopRefused:
		return name + " keeps running on " + r.HostName + ", because this computer is not allowed to stop it there."
	case RemoteStopGone:
		return name + " may still be running on " + r.HostName + ", which is no longer one of the connected computers."
	}
	return name + " on " + r.HostName + " has been stopped."
}
