//go:build !js

package session

import (
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestSideChatOnlyReads starts a side chat of a session with full access, lets it change things, and holds it back again.
func TestSideChatOnlyReads(t *testing.T) {
	prov := &mcpRecordingProvider{recordingProvider: recordingProvider{id: "plain"}}
	mgr, _ := newRewindTestManager(t, prov)
	mgr.SetRuntimeTools(RuntimeTools{MCPURL: "http://127.0.0.1:6767" + KajiMCPPath})
	parent := runTurns(t, mgr, "plain", "hi")
	if _, err := mgr.Update(protocol.UpdateSessionRequest{SessionID: parent.ID, Mode: protocol.SessionModeFullAccess}); err != nil {
		t.Fatal(err)
	}
	side, err := mgr.CreateSideChat(protocol.SideChatCreateRequest{ParentSessionID: parent.ID, Prompt: "Where is the parser?"})
	if err != nil {
		t.Fatal(err)
	}
	if !side.ReadOnly || side.Mode != protocol.SessionModeFullAccess {
		t.Fatalf("the side chat starts with readOnly %v in mode %q", side.ReadOnly, side.Mode)
	}
	waitTurnFinished(t, mgr, side.ID)
	turn := prov.lastTurn()
	if !turn.ReadOnly || !strings.Contains(turn.SystemPrompt, "only reads") {
		t.Fatalf("its turn has readOnly %v and is told %q", turn.ReadOnly, turn.SystemPrompt)
	}
	ask := func(tool, command string) protocol.PermissionResponseRequest {
		t.Helper()
		resp, err := turn.AskPermissionResponse(t.Context(), protocol.SessionPermissionRequest{ToolName: tool, Command: command})
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	for _, c := range []struct {
		tool, command string
		want          protocol.PermissionDecision
	}{
		{"Bash", "git status --short", protocol.PermissionAllowOnce},
		{"Bash", "touch notes.txt", protocol.PermissionDeny},
		{"Read", "", protocol.PermissionAllowOnce},
		{"Edit", "", protocol.PermissionDeny},
		{"mcp__github__create_issue", "", protocol.PermissionDeny},
		{"mcp__kaji__create_session", "", protocol.PermissionAllowOnce},
	} {
		if got := ask(c.tool, c.command); got.Decision != c.want || (got.Message != "") != (c.want == protocol.PermissionDeny) {
			t.Errorf("%s %q is answered with %+v, want %s", c.tool, c.command, got, c.want)
		}
	}

	set := func(id string, readOnly bool) (protocol.SessionSnapshot, error) {
		return mgr.Update(protocol.UpdateSessionRequest{SessionID: id, ReadOnly: &readOnly})
	}
	if _, err := set(parent.ID, true); err == nil {
		t.Error("a session that is no side chat was held to reading")
	}
	if a, err := set(side.ID, false); err != nil || a.ReadOnly {
		t.Fatalf("readOnly = %v, %v", a.ReadOnly, err)
	}
	if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: side.ID, Text: "Then fix it."}); err != nil {
		t.Fatal(err)
	}
	waitTurnFinished(t, mgr, side.ID)
	if turn := prov.lastTurn(); turn.ReadOnly || strings.Contains(turn.SystemPrompt, "only reads") {
		t.Errorf("the turn after the switch has readOnly %v and is told %q", turn.ReadOnly, turn.SystemPrompt)
	}
	// A turn that still runs is held back at once.
	if _, err := set(side.ID, true); err != nil {
		t.Fatal(err)
	}
	if got := ask("Bash", "touch notes.txt"); got.Decision != protocol.PermissionDeny {
		t.Errorf("a held side chat may write: %+v", got)
	}
	if a, err := mgr.Detach(side.ID); err != nil || a.ReadOnly {
		t.Errorf("a side chat that became a session has readOnly %v, %v", a.ReadOnly, err)
	}

	free, err := mgr.CreateSideChat(protocol.SideChatCreateRequest{ParentSessionID: parent.ID, AllowChanges: true})
	if err != nil || free.ReadOnly {
		t.Errorf("a side chat that may change things has readOnly %v, %v", free.ReadOnly, err)
	}
}

// TestReadOnlyRefusesSpoofedKajiMCP ensures a read-only side chat only auto-approves mcp__kaji__* when Kaji's own MCP server is actually attached to the session.
func TestReadOnlyRefusesSpoofedKajiMCP(t *testing.T) {
	req := protocol.SessionPermissionRequest{ToolName: "mcp__kaji__create_session"}
	if resp, done := readOnlyDecision(req, protocol.SessionModeFullAccess, t.TempDir(), false); !done || resp.Decision != protocol.PermissionDeny {
		t.Fatalf("spoofed mcp__kaji__* without own Kaji server got %+v (done=%v), want deny", resp, done)
	}
	if resp, done := readOnlyDecision(req, protocol.SessionModeFullAccess, t.TempDir(), true); !done || resp.Decision != protocol.PermissionAllowOnce {
		t.Fatalf("real mcp__kaji__* with own Kaji server got %+v (done=%v), want allow_once", resp, done)
	}
}
