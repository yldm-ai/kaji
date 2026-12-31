//go:build !js

package server

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// maxAccessSubject bounds the subject of an entry in the access log, in characters.
const maxAccessSubject = 500

// actor is who acts through the connection.
func (c *wsClient) actor() protocol.AccessActor {
	c.mu.Lock()
	defer c.mu.Unlock()
	a := protocol.AccessActor{PrincipalID: c.principalID, PrincipalName: c.principalName, ClientType: c.clientType, Transport: c.meta.transport, RemoteAddr: c.meta.remoteAddr}
	if i := c.meta.clientInfo; i != nil {
		a.Client, a.Platform = strings.TrimSpace(i.Name), i.Platform
	}
	return a
}

// recordAccess prepares an entry of the access log about what by is about to do, and returns what writes it once the outcome is known. Only what took effect is written. The session is read here, before an answer takes the request away and a deletion the title.
func (d *Daemon) recordAccess(by protocol.AccessActor, e protocol.AccessLogEntry) func(error) {
	if snap, ok := d.sessions.Get(e.SessionID); ok {
		e.SessionTitle = snap.Title
		if e.Subject == "" && e.Target != "" {
			e.Subject = d.askedSubject(snap, e.Target)
		}
	}
	return func(err error) {
		if err != nil {
			return
		}
		e.By, e.At = by, time.Now().UTC()
		e.Subject = strings.TrimSpace(redactDiagnostic(e.Subject))
		if r := []rune(e.Subject); len(r) > maxAccessSubject {
			e.Subject = string(r[:maxAccessSubject]) + "…"
		}
		// What was done is done, so a log that cannot be written is only reported.
		if err := d.store.AddAccessLog(e); err != nil {
			d.logger().Error("the access log could not be written", "action", e.Action, "by", by.Text(), "session", e.SessionID, "target", e.Target, "error", err)
		}
	}
}

// askedSubject is what the open request id of snap asks for, "" when there is none. An answer to a question is left out, since it can be a secret.
func (d *Daemon) askedSubject(snap protocol.SessionSnapshot, id string) string {
	a := d.asked(snap)
	for _, p := range snap.PendingPermissions {
		if p.ID == id {
			return joinSubject(p.ToolName, a.text(cmp.Or(p.Command, p.FilePath, p.Description, p.Title)))
		}
	}
	for _, q := range snap.PendingQuestions {
		if q.ID != id {
			continue
		}
		if q.Kind == "plan" {
			return joinSubject("plan", a.text(q.Title))
		}
		asked := make([]string, len(q.Questions))
		for i, item := range q.Questions {
			asked[i] = a.text(cmp.Or(item.Question, item.Header))
		}
		return cmp.Or(strings.Join(asked, "; "), a.text(q.Title))
	}
	return ""
}

func permissionEntry(req protocol.PermissionResponseRequest) protocol.AccessLogEntry {
	return protocol.AccessLogEntry{Action: protocol.PermissionAction(req.Decision), SessionID: req.SessionID, Target: req.PermissionID}
}

// questionEntry is about the answer to a question or a plan.
func (d *Daemon) questionEntry(req protocol.QuestionAnswerRequest) protocol.AccessLogEntry {
	e := protocol.AccessLogEntry{Action: protocol.AccessAnswered, SessionID: req.SessionID, Target: req.QuestionID}
	if req.Declined() {
		e.Action = protocol.AccessDeclined
	}
	snap, _ := d.sessions.Get(req.SessionID)
	if slices.ContainsFunc(snap.PendingQuestions, func(q protocol.SessionQuestionRequest) bool { return q.ID == req.QuestionID && q.Kind == "plan" }) {
		e.Action = protocol.AccessPlanRefused
		if req.Approved {
			e.Action = protocol.AccessPlanApproved
		}
	}
	return e
}

func sessionEntry(action protocol.AccessAction, sessionID string) protocol.AccessLogEntry {
	return protocol.AccessLogEntry{Action: action, SessionID: sessionID}
}

func deviceEntry(action protocol.AccessAction, p protocol.AccessPrincipal) protocol.AccessLogEntry {
	return protocol.AccessLogEntry{Action: action, Target: p.ID, Subject: joinSubject(p.Name, grantsText(p.Permissions))}
}

func invitationEntry(action protocol.AccessAction, inv protocol.PairingInvitation) protocol.AccessLogEntry {
	return protocol.AccessLogEntry{Action: action, Target: inv.ID, Subject: joinSubject(inv.Label, grantsText(inv.Permissions))}
}

// grantsText is the preset that perms are, or their names.
func grantsText(perms []protocol.DaemonPermission) string {
	return cmp.Or(string(protocol.PresetFor(perms)), strings.Join(permissionStrings(perms), ","))
}

func joinSubject(what, detail string) string {
	if what == "" || detail == "" {
		return what + detail
	}
	return what + ": " + detail
}
