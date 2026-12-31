//go:build !js

package main

import (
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
