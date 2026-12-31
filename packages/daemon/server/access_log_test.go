//go:build !js

package server

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestAccessLogSaysWhoApprovedAndStopped(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	home := t.TempDir()
	setPassword(t, home, "s3cret")
	d := startTestDaemon(t, home)
	owner, err := dialAs(t, d, "s3cret", client.EventHandlers{})
	if err != nil {
		t.Fatal(err)
	}
	inv, err := owner.CreateInvitation(ctx, protocol.CreateInvitationRequest{Label: "Demo phone", Preset: protocol.PresetOperator})
	if err != nil {
		t.Fatal(err)
	}
	phone, err := dialAs(t, d, inv.Offer.AuthToken, client.EventHandlers{})
	if err != nil {
		t.Fatal(err)
	}
	device := phone.ServerInfo().Access.PrincipalID

	// waiting starts a session that asks for a permission.
	waiting := func() (string, string) {
		t.Helper()
		ag, err := owner.CreateSession(ctx, protocol.CreateSessionRequest{Cwd: t.TempDir(), Prompt: "deploy it", Config: protocol.SessionConfig{Provider: "demo", Mode: protocol.SessionModeDefault}})
		if err != nil {
			t.Fatal(err)
		}
		for {
			snap, err := owner.GetSession(ctx, ag.ID)
			if err != nil {
				t.Fatal(err)
			}
			if len(snap.PendingPermissions) == 1 {
				return ag.ID, snap.PendingPermissions[0].ID
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	entries := func(req protocol.AccessLogRequest) []protocol.AccessLogEntry {
		t.Helper()
		list, err := owner.AccessLog(ctx, req)
		if err != nil {
			t.Fatal(err)
		}
		return list
	}
	newest := func(session string, action protocol.AccessAction) protocol.AccessLogEntry {
		t.Helper()
		list := entries(protocol.AccessLogRequest{SessionID: session, Limit: 1})
		if len(list) != 1 || list[0].Action != action {
			t.Fatalf("newest entry of %s: %+v, want %s", session, list, action)
		}
		return list[0]
	}

	// The phone approves: the entry has the device and what it allowed.
	first, request := waiting()
	answer := protocol.PermissionResponseRequest{SessionID: first, PermissionID: request, Decision: protocol.PermissionAllowOnce}
	if err := phone.ResolvePermission(ctx, answer); err != nil {
		t.Fatal(err)
	}
	e := newest(first, protocol.AccessAllowedOnce)
	if e.By.PrincipalID != device || e.By.PrincipalName != "Demo phone" || e.By.ClientType != protocol.ClientMobile || e.By.Transport == "" || e.Target != request || e.Subject == "" || e.SessionTitle == "" || time.Since(e.At) > time.Minute {
		t.Fatalf("approval by the phone: %+v", e)
	}
	// An answer that comes too late decided nothing.
	if err := owner.ResolvePermission(ctx, answer); err == nil {
		t.Fatal("the request was answered twice")
	}
	if list := entries(protocol.AccessLogRequest{SessionID: first}); len(list) != 1 {
		t.Fatalf("after a late answer: %+v", list)
	}

	// Another session refuses and stops with the tools of Kaji.
	second, request := waiting()
	tools, err := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, &sdkmcp.StreamableClientTransport{Endpoint: "http://" + d.Addr() + "/mcp/sessions?callerSessionId=" + first, HTTPClient: &http.Client{Transport: bearerRoundTripper{base: http.DefaultTransport, headers: map[string]string{"Authorization": "Bearer " + d.sessions.SessionToken(first)}}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tools.Close()
	call := func(name string, args map[string]any) {
		t.Helper()
		res, err := tools.CallTool(ctx, &sdkmcp.CallToolParams{Name: name, Arguments: args})
		if err != nil || res.IsError {
			t.Fatalf("%s: %+v, %v", name, res, err)
		}
	}
	call("respond_to_permission", map[string]any{"sessionId": second, "requestId": request, "decision": "deny"})
	if e := newest(second, protocol.AccessDenied); e.By.SessionID != first || e.By.PrincipalID != "" {
		t.Fatalf("refusal by a session: %+v", e)
	}
	call("cancel_session", map[string]any{"sessionId": second})
	if e := newest(second, protocol.AccessSessionStopped); e.By.SessionID != first {
		t.Fatalf("stop by a session: %+v", e)
	}

	// The owner stops and deletes. The entries outlive the session.
	if err := owner.AbortSession(ctx, second); err != nil {
		t.Fatal(err)
	}
	if e := newest(second, protocol.AccessSessionStopped); e.By.PrincipalID != protocol.OwnerPrincipalID {
		t.Fatalf("stop by the owner: %+v", e)
	}
	if err := owner.DeleteSession(ctx, second); err != nil {
		t.Fatal(err)
	}
	if e := newest(second, protocol.AccessSessionDeleted); e.SessionTitle == "" {
		t.Fatalf("deletion: %+v", e)
	}

	// Who manages access may read the log, and the log says who got it and lost it.
	if _, err := phone.AccessLog(ctx, protocol.AccessLogRequest{}); err == nil || !strings.Contains(err.Error(), "permission denied") {
		t.Fatalf("an operator read the log: %v", err)
	}
	if err := owner.RevokePrincipal(ctx, device); err != nil {
		t.Fatal(err)
	}
	unused, err := owner.CreateInvitation(ctx, protocol.CreateInvitationRequest{Preset: protocol.PresetOperator, Label: "Demo phone"})
	if err != nil {
		t.Fatal(err)
	}
	if err := owner.RevokeInvitation(ctx, unused.Invitation.ID); err != nil {
		t.Fatal(err)
	}
	if err := owner.RevokeInvitation(ctx, unused.Invitation.ID); err == nil {
		t.Fatal("an invitation was revoked twice")
	}
	var access []protocol.AccessAction
	for _, e := range slices.Backward(entries(protocol.AccessLogRequest{})) {
		if e.Action == protocol.AccessInvitationRevoked && (e.Target != unused.Invitation.ID || e.By.PrincipalID != protocol.OwnerPrincipalID) {
			t.Errorf("a revoked invitation: %+v", e)
		}
		if strings.HasPrefix(string(e.Action), "access.") {
			access = append(access, e.Action)
			if !strings.Contains(e.Subject, "Demo phone: operator") {
				t.Errorf("%s without the device and its rights: %+v", e.Action, e)
			}
			if e.Action == protocol.AccessPaired && (e.By.PrincipalID != device || e.Target != device) {
				t.Errorf("paired: %+v", e)
			}
		}
	}
	if want := []protocol.AccessAction{protocol.AccessInvited, protocol.AccessPaired, protocol.AccessRevoked, protocol.AccessInvited, protocol.AccessInvitationRevoked}; !slices.Equal(access, want) {
		t.Fatalf("access entries %v, want %v", access, want)
	}
	if list := entries(protocol.AccessLogRequest{PrincipalID: device}); len(list) != 2 {
		t.Fatalf("a revoked device lost its entries: %+v", list)
	}
}

// TestAccessLogTellsADeclinedQuestionFromAnAnswer uses the question of the demo agent, which has one header, "Storage".
func TestAccessLogTellsADeclinedQuestionFromAnAnswer(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	d := startTestDaemon(t, t.TempDir())
	owner, err := dialAs(t, d, "", client.EventHandlers{})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		answer protocol.QuestionAnswerRequest
		want   protocol.AccessAction
	}{
		{protocol.QuestionAnswerRequest{Approved: true, Answers: map[string]string{"Storage": "SQLite WAL"}}, protocol.AccessAnswered},
		{protocol.QuestionAnswerRequest{}, protocol.AccessDeclined},
		{protocol.QuestionAnswerRequest{Feedback: "decide it yourself"}, protocol.AccessDeclined},
	} {
		ag, err := owner.CreateSession(ctx, protocol.CreateSessionRequest{Cwd: t.TempDir(), Prompt: "ask a question", Config: protocol.SessionConfig{Provider: "demo", Mode: protocol.SessionModeFullAccess}})
		if err != nil {
			t.Fatal(err)
		}
		waitFor(t, 20*time.Second, "the question", func() bool {
			snap, err := owner.GetSession(ctx, ag.ID)
			if err != nil || len(snap.PendingQuestions) != 1 {
				return false
			}
			c.answer.SessionID, c.answer.QuestionID = ag.ID, snap.PendingQuestions[0].ID
			return true
		})
		if err := owner.AnswerQuestion(ctx, c.answer); err != nil {
			t.Fatal(err)
		}
		list, err := owner.AccessLog(ctx, protocol.AccessLogRequest{SessionID: ag.ID})
		if err != nil || len(list) != 1 || list[0].Action != c.want {
			t.Errorf("answer %+v is logged as %+v, %v, want %s", c.answer, list, err, c.want)
		}
	}
}
