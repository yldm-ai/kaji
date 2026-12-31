package protocol

import (
	"strings"
	"time"
)

// The access log says who approved, answered or stopped something on this daemon, and who changed who may reach it.
const (
	MsgAccessLogListReq  = "access.log.list.request"
	MsgAccessLogListResp = "access.log.list.response"
)

// AccessAction is what somebody did.
type AccessAction string

const (
	AccessAllowedOnce     AccessAction = "permission.allowed_once"
	AccessAllowedAlways   AccessAction = "permission.allowed_always"
	AccessDenied          AccessAction = "permission.denied"
	AccessAnswered        AccessAction = "question.answered"
	AccessDeclined        AccessAction = "question.declined"
	AccessPlanApproved    AccessAction = "plan.approved"
	AccessPlanRefused     AccessAction = "plan.refused"
	AccessTurnStopped     AccessAction = "turn.stopped"
	AccessSessionStopped  AccessAction = "session.stopped"
	AccessSessionArchived AccessAction = "session.archived"
	AccessSessionDeleted  AccessAction = "session.deleted"
	AccessWorkStopped     AccessAction = "background_work.stopped"
	AccessSwarmEnded      AccessAction = "swarm.ended"
	AccessTerminalKilled  AccessAction = "terminal.killed"
	AccessInvited         AccessAction = "access.invited"
	AccessPaired          AccessAction = "access.paired"
	AccessChanged         AccessAction = "access.changed"
	AccessRevoked         AccessAction = "access.revoked"
	// AccessInvitationRevoked takes back an invitation that nobody used.
	AccessInvitationRevoked AccessAction = "access.invitation_revoked"
)

// PermissionAction is the action of a decision about a permission request.
func PermissionAction(d PermissionDecision) AccessAction {
	switch d {
	case PermissionAllowOnce:
		return AccessAllowedOnce
	case PermissionAllowAlways:
		return AccessAllowedAlways
	}
	return AccessDenied
}

// AccessActor is who did something. The daemon knows PrincipalID, Transport and RemoteAddr itself; Client and Platform are what the app says of itself.
type AccessActor struct {
	// PrincipalID is OwnerPrincipalID, the ID of a paired device or MCP client, or empty for a session or a person in a chat service.
	PrincipalID   string     `json:"principalId,omitempty"`
	PrincipalName string     `json:"principalName,omitempty"`
	Client        string     `json:"client,omitempty"`
	Platform      string     `json:"platform,omitempty"`
	ClientType    ClientType `json:"clientType,omitempty"`
	Transport     string     `json:"transport,omitempty"`
	RemoteAddr    string     `json:"remoteAddr,omitempty"`
	// SessionID is the session whose agent did it with a tool of Kaji.
	SessionID string `json:"sessionId,omitempty"`
	// Person answered in the chat service Service.
	Person  string           `json:"person,omitempty"`
	Service BotConnectorKind `json:"service,omitempty"`
}

// Text names the actor in English.
func (a AccessActor) Text() string {
	switch {
	case a.Person != "":
		return a.Person + " in " + string(a.Service)
	case a.SessionID != "":
		return "session " + a.SessionID
	}
	who := a.PrincipalName
	if who == "" {
		who = a.PrincipalID
	}
	var with []string
	for _, s := range []string{a.Client, a.Platform} {
		if s != "" && s != who {
			with = append(with, s)
		}
	}
	if len(with) == 0 && a.ClientType != "" {
		with = append(with, string(a.ClientType))
	}
	if len(with) == 0 {
		return who
	}
	return who + " (" + strings.Join(with, ", ") + ")"
}

// AccessLogEntry is one thing somebody did. It is written once it took effect.
type AccessLogEntry struct {
	ID     int64        `json:"id"`
	At     time.Time    `json:"at"`
	Action AccessAction `json:"action"`
	By     AccessActor  `json:"by"`
	// SessionID and SessionTitle are the session it was done to, as it was called then.
	SessionID    string `json:"sessionId,omitempty"`
	SessionTitle string `json:"sessionTitle,omitempty"`
	// Target is the ID of what else it was done to: a request, a terminal, a swarm or a device.
	Target string `json:"target,omitempty"`
	// Subject is what was asked for or who got access, with secrets masked and long texts cut.
	Subject string `json:"subject,omitempty"`
}

// AccessLogRequest reads the log, newest first. Empty fields match everything.
type AccessLogRequest struct {
	SessionID   string `json:"sessionId,omitempty"`
	PrincipalID string `json:"principalId,omitempty"`
	// Before is the ID of the oldest entry already read, 0 to start with the newest.
	Before int64 `json:"before,omitempty"`
	Limit  int   `json:"limit,omitempty"`
}

type AccessLogResponse struct {
	Entries []AccessLogEntry `json:"entries"`
}
