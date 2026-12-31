//go:build !js

package main

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/apps/cli/internal/sessioncmd"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// An empty permission ID, as an unset shell variable gives, must not answer every pending request, and neither must an ID that --all would override.
func TestPermitRefusesAnUnclearRequest(t *testing.T) {
	addr := startScriptedDaemon(t, "", map[string]any{
		protocol.MsgFetchSessionReq:   protocol.SessionSnapshot{ID: "se-1", PendingPermissions: []protocol.SessionPermissionRequest{{ID: "perm-a"}, {ID: "perm-b"}}},
		protocol.MsgPermissionRespReq: map[string]any{},
	})
	for _, action := range []string{"allow", "deny"} {
		cliFails(t, addr, "permission ID", "permit", action, "se-1", "")
		cliFails(t, addr, "--all", "permit", action, "se-1", "perm-a", "--all")
	}
	// The changed input of one tool must not become that of every other tool that waits.
	cliFails(t, addr, "--input is for one request", "permit", "allow", "se-1", "--input", `{"command":"ls"}`)
	cliFails(t, addr, "--input is for one request", "permit", "allow", "se-1", "--all", "--input", `{"command":"ls"}`)
	runCLICapture(t, addr, "permit", "allow", "se-1", "perm-a", "--input", `{"command":"ls"}`)
}

// A permission ID alone names the session it waits in, as long as it waits in one only.
func TestPermitFindsTheSessionOfAPermission(t *testing.T) {
	var answered []protocol.PermissionResponseRequest
	addr := startScriptedDaemon(t, "", map[string]any{
		protocol.MsgFetchSessionReq: scriptedReply(func(data json.RawMessage) (any, error) {
			var req struct {
				SessionID string `json:"sessionId"`
			}
			if err := json.Unmarshal(data, &req); err != nil || req.SessionID != "se-1" {
				return nil, errors.New("session not found")
			}
			return protocol.SessionSnapshot{ID: "se-1", PendingPermissions: []protocol.SessionPermissionRequest{{ID: "perm-a"}, {ID: "req-7"}}}, nil
		}),
		protocol.MsgFetchSessionsReq: []protocol.SessionSnapshot{
			{ID: "se-1", PendingPermissions: []protocol.SessionPermissionRequest{{ID: "perm-a"}, {ID: "req-7"}}},
			{ID: "se-2", PendingPermissions: []protocol.SessionPermissionRequest{{ID: "perm-b"}, {ID: "req-7"}}},
		},
		protocol.MsgPermissionRespReq: scriptedReply(func(data json.RawMessage) (any, error) {
			var req protocol.PermissionResponseRequest
			err := json.Unmarshal(data, &req)
			answered = append(answered, req)
			return map[string]any{}, err
		}),
	})
	runCLICapture(t, addr, "permit", "allow", "perm-b")
	runCLICapture(t, addr, "permit", "deny", "perm-a")
	if len(answered) != 2 || answered[0].SessionID != "se-2" || answered[0].PermissionID != "perm-b" || answered[0].Decision != protocol.PermissionAllowOnce ||
		answered[1].SessionID != "se-1" || answered[1].PermissionID != "perm-a" || answered[1].Decision != protocol.PermissionDeny {
		t.Fatalf("answered %+v", answered)
	}
	for _, action := range []string{"allow", "deny"} {
		cliFails(t, addr, "waits in 2 sessions, so give the session before it: se-1, se-2", "permit", action, "req-7")
		// A part of an ID is not enough to answer something that nobody named the session of.
		cliFails(t, addr, "kaji permit ls", "permit", action, "perm")
		cliFails(t, addr, "--all takes a session", "permit", action, "perm-a", "--all")
	}
	cliFails(t, addr, "permission ID is required", "permit", "deny", "se-1")
	if len(answered) != 2 {
		t.Fatalf("a refused command answered %+v", answered[2:])
	}
}

// Every ID starts with nothing, so an empty argument must not name the only terminal.
func TestTerminalCommandsRefuseAnEmptyID(t *testing.T) {
	addr := startScriptedDaemon(t, "", map[string]any{
		protocol.MsgTerminalListReq: []protocol.TerminalInfo{{ID: "term-1", Title: "build"}},
		protocol.MsgTerminalKillReq: map[string]any{},
	})
	cliFails(t, addr, "terminal ID is empty", "terminal", "kill", "")
	runCLICapture(t, addr, "terminal", "kill", "term")
}

// A directory left empty, as an unset shell variable gives, must not turn into every session, nor empty permissions into those of the preset.
func TestEmptyValuesDoNotWidenACommand(t *testing.T) {
	d := startCLIDaemon(t)
	run := cliJSON[sessioncmd.RunResult](t, d.Addr(), "run", "--provider", "demo", "--cwd", t.TempDir(), "inspect the repo")
	cliFails(t, d.Addr(), "empty", "delete", "--all", "--cwd", "")
	if _, err := d.cl.GetSession(d.ctx, run.SessionID); err != nil {
		t.Fatalf("the session is gone: %v", err)
	}
	cliFails(t, d.Addr(), "--permissions", "daemon", "invite", "--permissions", "")
	if list, err := d.cl.ListInvitations(d.ctx); err != nil || len(list) != 0 {
		t.Fatalf("invitations = %+v, %v", list, err)
	}
}

// The background and subagent commands take a session the way every other session command does: by ID, prefix or title.
func TestBackgroundCommandsTakeAnySessionReference(t *testing.T) {
	d := startCLIDaemon(t)
	run := cliJSON[sessioncmd.RunResult](t, d.Addr(), "run", "--provider", "demo", "--cwd", t.TempDir(), "--title", "Parent work", "inspect the repo")
	child, err := d.cl.CreateSession(d.ctx, protocol.CreateSessionRequest{CallerSessionID: run.SessionID, Config: protocol.SessionConfig{Provider: "demo"}, Cwd: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	for _, ref := range []string{run.SessionID, strings.TrimPrefix(run.SessionID, "se-")[:6], "Parent work"} {
		runCLICapture(t, d.Addr(), "session", "background", "ls", ref)
		list := cliJSON[struct{ Sessions []protocol.SessionSnapshot }](t, d.Addr(), "session", "subagents", "ls", ref)
		if len(list.Sessions) != 1 || list.Sessions[0].ID != child.ID {
			t.Errorf("subagents of %q = %+v, want %s", ref, list.Sessions, child.ID)
		}
	}
	runCLICapture(t, d.Addr(), "session", "subagents", "archive-finished", "Parent work")
}

func TestArchiveFinishedReportsFailures(t *testing.T) {
	addr := startScriptedDaemon(t, "", map[string]any{
		protocol.MsgFetchSessionReq:             protocol.SessionSnapshot{ID: "se-1"},
		protocol.MsgArchiveFinishedSubagentsReq: protocol.ArchiveFinishedSubagentsResponse{ParentSessionID: "se-1", Failures: []string{"se-2: worktree is busy"}},
	})
	cliFails(t, addr, "se-2: worktree is busy", "session", "subagents", "archive-finished", "se-1")
}

// The daemon knows a watch by the whole ID of its session. A shortened one used to find nothing, which read as if nothing was watched.
func TestPullRequestWatchesTakeAShortSessionID(t *testing.T) {
	answer := func(found, missing any) scriptedReply {
		return func(data json.RawMessage) (any, error) {
			var req struct {
				SessionID string `json:"sessionId"`
			}
			if err := json.Unmarshal(data, &req); err != nil {
				return nil, err
			}
			if req.SessionID != "se-1a2b3c4d" {
				return missing, nil
			}
			return found, nil
		}
	}
	const url = "https://example.com/pull/7"
	addr := startScriptedDaemon(t, "", map[string]any{
		protocol.MsgFetchSessionsReq:          []protocol.SessionSnapshot{{ID: "se-1a2b3c4d"}},
		protocol.MsgChangeRequestWatchListReq: answer([]protocol.ChangeRequestWatch{{SessionID: "se-1a2b3c4d", URL: url}}, []protocol.ChangeRequestWatch{}),
		protocol.MsgChangeRequestUnsubReq:     answer(protocol.ChangeRequestUnsubscription{URL: url, Removed: true}, protocol.ChangeRequestUnsubscription{URL: url}),
	})
	if list := cliJSON[[]protocol.ChangeRequestWatch](t, addr, "pr", "watches", "--session", "1a2b"); len(list) != 1 {
		t.Errorf("watches of a short session ID = %+v", list)
	}
	if res := cliJSON[protocol.ChangeRequestUnsubscription](t, addr, "pr", "unwatch", url, "--session", "1a2b"); !res.Removed {
		t.Errorf("unwatch for a short session ID = %+v", res)
	}
	cliFails(t, addr, "se-9f", "pr", "watches", "--session", "se-9f")
}
