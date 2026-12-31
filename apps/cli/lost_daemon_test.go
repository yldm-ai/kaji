//go:build !js

package main

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// A command that waits for the daemon's events must fail when the daemon goes away. It used to wait for events that could no longer come, and file watch ended as if it had been interrupted.
func TestWaitingCommandsFailWhenTheDaemonIsLost(t *testing.T) {
	for _, tc := range []struct {
		name    string
		last    string
		replies map[string]any
		args    []string
	}{
		{
			name: "session move",
			last: protocol.MsgSessionMoveStartReq,
			replies: map[string]any{
				protocol.MsgFetchSessionReq:        protocol.SessionSnapshot{ID: "se-1"},
				protocol.MsgSessionMoveEstimateReq: protocol.SessionMoveEstimate{HostName: "studio"},
				protocol.MsgSessionMoveStartReq:    protocol.SessionMoveSnapshot{ID: "move-1", SessionID: "se-1", Phase: protocol.SessionMoveSending},
			},
			args: []string{"session", "move", "se-1", "--to", "studio"},
		},
		{
			name: "creation status",
			last: protocol.MsgCreationSubscribeReq,
			replies: map[string]any{
				protocol.MsgCreationSubscribeReq: protocol.CreationSubscribeResponse{Snapshot: &protocol.CreationSnapshot{Kind: protocol.CreationKindSession, IdempotencyKey: "key", Phase: protocol.CreationAccepted}},
			},
			args: []string{"creation", "status", "session", "key", "--follow"},
		},
		{
			name: "live mirror",
			last: protocol.MsgMirrorStartReq,
			replies: map[string]any{
				protocol.MsgMirrorStartReq: protocol.MirrorSnapshot{ID: "mirror-1", State: protocol.MirrorSyncing},
			},
			args: []string{"mirror", "se-1", "."},
		},
		{
			name: "file watch",
			last: protocol.MsgFileSubscribeReq,
			replies: map[string]any{
				protocol.MsgFileSubscribeReq: protocol.FileSubscribeResponse{SubscriptionID: "sub-1", Initial: protocol.FileVersion{Status: protocol.FileVersionReady, Path: "a.txt"}},
			},
			args: []string{"file", "watch", "a.txt"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			addr := startScriptedDaemon(t, tc.last, tc.replies)
			done := make(chan error, 1)
			go func() { done <- runCLIError(addr, tc.args...) }()
			select {
			case err := <-done:
				if err == nil {
					t.Fatalf("kaji %v succeeded although the daemon was lost", tc.args)
				}
				if strings.Contains(err.Error(), "unexpected request") {
					t.Fatal(err)
				}
			case <-time.After(20 * time.Second):
				t.Fatalf("kaji %v still waits after the daemon was lost", tc.args)
			}
		})
	}
}

// With --follow the command waits for the creation, so its exit status tells how that ended. Without it the state was asked for, and a failed creation has one.
func TestCreationStatusFollowsToTheOutcome(t *testing.T) {
	addr := startScriptedDaemon(t, "", map[string]any{
		protocol.MsgCreationSubscribeReq: protocol.CreationSubscribeResponse{Snapshot: &protocol.CreationSnapshot{Kind: protocol.CreationKindSession, IdempotencyKey: "key", Phase: protocol.CreationFailed, Error: "setup hook failed"}},
	})
	cliFails(t, addr, "setup hook failed", "creation", "status", "session", "key", "--follow")
	runCLICapture(t, addr, "creation", "status", "session", "key")
}

// A message whose answer was lost may have arrived, so the error says how to send it again without the session getting it twice.
func TestSendSaysHowToSendAgain(t *testing.T) {
	session := protocol.SessionSnapshot{ID: "se-1", Status: protocol.SessionStatusRunning}
	var got []string
	replies := map[string]any{protocol.MsgFetchSessionReq: session}
	replies[protocol.MsgSendSessionMsgReq] = scriptedReply(func(data json.RawMessage) (any, error) {
		var req protocol.SendSessionMessageRequest
		err := json.Unmarshal(data, &req)
		got = append(got, req.ClientMessageID)
		return session, err
	})
	replies[protocol.MsgWaitForFinishReq] = noReply{}
	addr := startScriptedDaemon(t, "", replies)
	cliFails(t, addr, "kaji wait se-1", "send", "se-1", "a long question")

	replies[protocol.MsgWaitForFinishReq] = scriptedReply(func(json.RawMessage) (any, error) { return nil, errors.New("session not found") })
	if err := runCLIError(startScriptedDaemon(t, "", replies), "send", "se-1", "a long question"); err == nil || strings.Contains(err.Error(), "kaji wait") {
		t.Errorf("the refusal of a wait: %v", err)
	}
	got = nil

	replies = map[string]any{protocol.MsgFetchSessionReq: session, protocol.MsgSendSessionMsgReq: noReply{}}
	err := runCLIError(startScriptedDaemon(t, "", replies), "send", "se-1", "a long question")
	id := messageIDIn(t, err)
	runCLICapture(t, addr, "send", "se-1", "a long question", "--no-wait", "--message-id", id)
	if len(got) != 1 || got[0] != id {
		t.Errorf("IDs of the messages = %v, want %s", got, id)
	}
}

// messageIDIn is the ID that an error suggests for sending a message again.
func messageIDIn(t *testing.T, err error) string {
	t.Helper()
	if err == nil {
		t.Fatal("a message without an answer counts as sent")
	}
	_, id, _ := strings.Cut(err.Error(), "--message-id ")
	id, _, _ = strings.Cut(id, " ")
	if id == "" {
		t.Fatalf("the error names no message ID: %v", err)
	}
	return id
}

func TestSideChatSaysHowToAskAgain(t *testing.T) {
	session := protocol.SessionSnapshot{ID: "se-1", Status: protocol.SessionStatusIdle}
	side := protocol.SessionSnapshot{ID: "se-side", SideChatOf: "se-1", Status: protocol.SessionStatusRunning}
	var got []string
	create := scriptedReply(func(data json.RawMessage) (any, error) {
		var req protocol.SideChatCreateRequest
		err := json.Unmarshal(data, &req)
		got = append(got, req.ClientMessageID)
		return protocol.SideChatCreateResponse{Session: side}, err
	})
	lost := startScriptedDaemon(t, "", map[string]any{protocol.MsgFetchSessionReq: session, protocol.MsgSessionSideChatCreateReq: noReply{}})
	id := messageIDIn(t, runCLIError(lost, "session", "side-chat", "se-1", "Is it done?"))

	addr := startScriptedDaemon(t, "", map[string]any{protocol.MsgFetchSessionReq: session, protocol.MsgSessionSideChatCreateReq: create, protocol.MsgWaitForFinishReq: noReply{}})
	runCLICapture(t, addr, "session", "side-chat", "se-1", "Is it done?", "--no-wait", "--message-id", id)
	if len(got) != 1 || got[0] != id {
		t.Errorf("IDs of the questions = %v, want %s", got, id)
	}
	// The side chat has the question by then.
	cliFails(t, addr, "kaji wait se-side", "session", "side-chat", "se-1", "Is it done?")
}

func TestReviewNotesSaysHowToSendAgain(t *testing.T) {
	ws := protocol.Workspace{ID: "ws-1", Cwd: t.TempDir()}
	session := protocol.SessionSnapshot{ID: "se-1", WorkspaceID: "ws-1", Status: protocol.SessionStatusIdle}
	var got []string
	replies := func(send, mark any) map[string]any {
		return map[string]any{
			protocol.MsgFetchWorkspacesReq:    []protocol.Workspace{ws},
			protocol.MsgFetchSessionReq:       session,
			protocol.MsgReviewNoteListReq:     protocol.ReviewNotesUpdate{Notes: []protocol.ReviewNote{{ID: "rn-1", File: "a.go", Side: protocol.ReviewNoteSideNew, Body: "Rename this", Outdated: true}}},
			protocol.MsgCheckoutStatusReq:     protocol.CheckoutStatus{},
			protocol.MsgSendSessionMsgReq:     send,
			protocol.MsgReviewNoteMarkSentReq: mark,
		}
	}
	take := scriptedReply(func(data json.RawMessage) (any, error) {
		var req protocol.SendSessionMessageRequest
		err := json.Unmarshal(data, &req)
		got = append(got, req.ClientMessageID)
		return session, err
	})
	send := []string{"review", "notes", "send", "--workspace", "ws-1", "--session", "se-1"}
	id := messageIDIn(t, runCLIError(startScriptedDaemon(t, "", replies(noReply{}, noReply{})), send...))
	// The notes arrived, but stay open.
	if marked := messageIDIn(t, runCLIError(startScriptedDaemon(t, "", replies(take, noReply{})), append(send, "--message-id", id)...)); marked != id {
		t.Errorf("the ID to mark the notes with = %s, want %s", marked, id)
	}
	runCLICapture(t, startScriptedDaemon(t, "", replies(take, protocol.ReviewNotesUpdate{})), append(send, "--message-id", id)...)
	if len(got) != 2 || got[0] != id || got[1] != id {
		t.Errorf("IDs of the messages = %v, want %s twice", got, id)
	}
}

// A run that asks again for an answer of the right form goes on when the daemon was replaced meanwhile, and its question keeps its ID.
func TestRunWithASchemaGoesOnAfterALostAnswer(t *testing.T) {
	ws := protocol.Workspace{ID: "ws-1", Cwd: t.TempDir()}
	session := protocol.SessionSnapshot{ID: "se-1", Cwd: ws.Cwd, WorkspaceID: ws.ID, Status: protocol.SessionStatusIdle}
	var sent []string
	answer := "no JSON"
	replies := map[string]any{
		protocol.MsgFetchWorkspacesReq: []protocol.Workspace{ws},
		protocol.MsgFetchSessionReq:    session,
		protocol.MsgCreateSessionReq:   session,
		protocol.MsgProvidersListReq:   []protocol.ProviderSnapshotEntry{{Provider: "demo", Status: "ready", Enabled: true}},
		protocol.MsgSendSessionMsgReq: scriptedReply(func(data json.RawMessage) (any, error) {
			var req protocol.SendSessionMessageRequest
			if err := json.Unmarshal(data, &req); err != nil {
				return nil, err
			}
			if sent = append(sent, req.ClientMessageID); len(sent) == 1 {
				return noReply{}, nil
			}
			answer = `{"verdict":"good"}`
			return session, nil
		}),
		protocol.MsgWaitForFinishReq: scriptedReply(func(json.RawMessage) (any, error) {
			return protocol.WaitForFinishResponse{Session: session, LastMessage: answer}, nil
		}),
	}
	run := []string{"run", "--provider", "demo", "--workspace", "ws-1", "--output-schema", `{"type":"object","required":["verdict"]}`, "--idempotency-key", "key-1", "review"}
	if out := runCLICapture(t, startScriptedDaemon(t, "", replies), run...); !strings.Contains(out, "good") {
		t.Errorf("output = %q", out)
	}
	if len(sent) != 2 || sent[0] == "" || sent[0] != sent[1] {
		t.Errorf("IDs of the second question = %v, want the same twice", sent)
	}

	replies[protocol.MsgWaitForFinishReq] = noReply{}
	err := runCLIError(startScriptedDaemon(t, "", replies), run...)
	if err == nil || !strings.Contains(err.Error(), "--idempotency-key key-1") {
		t.Errorf("the error of a wait that broke off: %v", err)
	}
}

func TestBotWriteSaysThatTheMessageMayHaveArrived(t *testing.T) {
	addr := startScriptedDaemon(t, "", map[string]any{protocol.MsgBotChatSendReq: noReply{}})
	cliFails(t, addr, "The chat may have got the message", "bot", "write", "conn-1:7", "hello")
}

// A run in a workspace's terminal starts its session there. When the daemon cannot say which workspaces it has, a workspace of the run's own would put the session somewhere else.
func TestRunMakesNoWorkspaceWhenItsOwnCannotBeLookedUp(t *testing.T) {
	created := 0
	addr := startScriptedDaemon(t, "", map[string]any{
		protocol.MsgFetchWorkspacesReq: scriptedReply(func(json.RawMessage) (any, error) { return nil, errors.New("database is locked") }),
		protocol.MsgProvidersListReq:   []protocol.ProviderSnapshotEntry{{Provider: "demo", Status: "ready", Enabled: true}},
		protocol.MsgProjectListReq:     []protocol.Project{},
		protocol.MsgCreateWorkspaceReq: scriptedReply(func(json.RawMessage) (any, error) {
			created++
			return protocol.CreateWorkspaceResponse{Workspace: protocol.Workspace{ID: "ws-2"}}, nil
		}),
		protocol.MsgCreateSessionReq: protocol.SessionSnapshot{ID: "se-1", WorkspaceID: "ws-2"},
	})
	t.Setenv("KAJI_HOST", addr)
	t.Setenv("KAJI_WORKSPACE_ID", "ws-1")
	out, err := runCLI(t, "run", "--provider", "demo", "--no-wait", "inspect the repo")
	if err == nil || !strings.Contains(err.Error(), "ws-1") || !strings.Contains(err.Error(), "database is locked") {
		t.Errorf("run = %q, %v", out, err)
	}
	if created != 0 {
		t.Errorf("the run made %d workspaces", created)
	}
}
