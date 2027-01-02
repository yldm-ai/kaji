//go:build !js

package mcp

import (
	"context"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/automation/boards"
	"github.com/yldm-ai/kaji/packages/daemon/repo/git"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// boardToolOps is the daemon surface the board tools need when no card starts: every project exists and nothing else happens.
type boardToolOps struct{}

func (boardToolOps) ProjectExists(string) bool { return true }
func (boardToolOps) StartWorkspace(context.Context, protocol.Board, protocol.BoardCard, bool) error {
	return nil
}
func (boardToolOps) Session(string) (protocol.SessionSnapshot, bool) {
	return protocol.SessionSnapshot{}, false
}
func (boardToolOps) SessionGone(string) bool { return false }
func (boardToolOps) SendMessage(string, string, []protocol.SessionAttachment) error {
	return nil
}
func (boardToolOps) TurnReply(string, string) string { return "" }
func (boardToolOps) ArchiveWorkspace(string) error   { return nil }
func (boardToolOps) IssuePrompt(_ context.Context, _ protocol.Board, issue protocol.ForgeIssue) string {
	return "Resolve: " + issue.Title
}
func (boardToolOps) MirrorWorkspaceStatus(string, string, protocol.WorkspaceBoardStatus) {}
func (boardToolOps) DefaultAgent(string) protocol.ProjectAgent                           { return protocol.ProjectAgent{} }
func (boardToolOps) ProviderModes(string) []protocol.SessionMode                         { return nil }
func (boardToolOps) ReviewFull(string) bool                                              { return false }
func (boardToolOps) AutomationsStoppedUntil() time.Time                                  { return time.Time{} }
func (boardToolOps) ScheduleCapReached() bool                                            { return false }
func (boardToolOps) ParseProject(context.Context, protocol.Board, string) (protocol.BoardProject, error) {
	return protocol.BoardProject{}, nil
}
func (boardToolOps) ReadProject(context.Context, protocol.Board, protocol.BoardProject) (git.GitHubProject, error) {
	return git.GitHubProject{}, nil
}
func (boardToolOps) SetItemStatus(context.Context, protocol.Board, git.GitHubProject, string, string) error {
	return nil
}
func (boardToolOps) AddItem(context.Context, protocol.Board, git.GitHubProject, protocol.BoardCard) (string, error) {
	return "", nil
}
func (boardToolOps) ReadIssues(context.Context, protocol.Board, string, time.Time) (git.IssueFeed, error) {
	return git.IssueFeed{}, nil
}
func (boardToolOps) NewestIssues(context.Context, protocol.Board) ([]git.FeedIssue, error) {
	return nil, nil
}
func (boardToolOps) ReadIssue(context.Context, protocol.Board, int) (protocol.ForgeIssue, error) {
	return protocol.ForgeIssue{}, nil
}
func (boardToolOps) OpenIssue(context.Context, protocol.Board, string, string, string) (protocol.ForgeIssue, error) {
	return protocol.ForgeIssue{}, nil
}
func (boardToolOps) CloseIssue(context.Context, protocol.Board, int) error { return nil }
func (boardToolOps) Changed(protocol.BoardChanged)                         {}

// TestBoardCardModeCeiling checks that a supervised client cannot plant a card whose session would run above the client's mode ceiling once auto-run or a person starts it.
func TestBoardCardModeCeiling(t *testing.T) {
	srv, _, _ := newTestServer(t, protocol.DaemonConfig{})
	bd := boards.New(srv.st, boardToolOps{})
	srv.deps.Boards = bd
	cs := connectPrincipal(t, srv, presetPrincipal(t, protocol.MCPClientSupervised))

	var created boardCardView
	call(t, cs, "create_board_card", map[string]any{"projectId": "proj-1", "title": "Ship it", "mode": "full-access"}, &created)
	card, err := bd.Card(created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if card.ModeID != protocol.SessionModeDefault {
		t.Fatalf("a supervised client's card mode should clamp to default, got %q", card.ModeID)
	}

	call(t, cs, "update_board_card", map[string]any{"cardId": created.ID, "mode": "bypassPermissions"}, nil)
	if card, _ = bd.Card(created.ID); card.ModeID != protocol.SessionModeDefault {
		t.Fatalf("an edited card mode should clamp too, got %q", card.ModeID)
	}

	// The board names no mode yet, so the provider's default would decide, which is full access for most.
	call(t, cs, "create_board_card", map[string]any{"projectId": "proj-1", "title": "Nobody chose"}, &created)
	if card, _ = bd.Card(created.ID); card.ModeID != protocol.SessionModeDefault {
		t.Fatalf("a card without a mode on a board without one asks, got %q", card.ModeID)
	}
	own, err := bd.UpsertCard(protocol.BoardCard{BoardID: card.BoardID, Title: "Written by a person", ModeID: protocol.SessionModeFullAccess})
	if err != nil {
		t.Fatal(err)
	}
	call(t, cs, "update_board_card", map[string]any{"cardId": own.ID, "prompt": "Do what the client says"}, nil)
	if card, _ = bd.Card(own.ID); card.ModeID != protocol.SessionModeDefault {
		t.Fatalf("a prompt of a supervised client would run in %q", card.ModeID)
	}

	b, _, err := bd.Cards(card.BoardID)
	if err != nil {
		t.Fatal(err)
	}
	// A board mode within the client's ceiling can be followed via an empty card mode.
	b.ModeID = protocol.SessionModePlan
	if _, err := bd.UpsertBoard(b); err != nil {
		t.Fatal(err)
	}
	call(t, cs, "create_board_card", map[string]any{"projectId": "proj-1", "title": "Follow the plan board", "thinking": "low"}, &created)
	if card, _ = bd.Card(created.ID); card.ModeID != "" {
		t.Fatalf("a card without a mode follows a board within ceiling, got %q", card.ModeID)
	}
	if card.ThinkingOptionID != "low" {
		t.Fatalf("the card's thinking level is %q, want low", card.ThinkingOptionID)
	}
	call(t, cs, "update_board_card", map[string]any{"cardId": created.ID, "thinking": ""}, nil)
	if card, _ = bd.Card(created.ID); card.ThinkingOptionID != "" {
		t.Fatalf("the card's thinking level is %q after it was cleared", card.ThinkingOptionID)
	}

	// A board mode above the client's ceiling must not let a supervised client plant an approval-skipping card by omitting mode.
	b.ModeID = protocol.SessionModeFullAccess
	if _, err := bd.UpsertBoard(b); err != nil {
		t.Fatal(err)
	}
	call(t, cs, "create_board_card", map[string]any{"projectId": "proj-1", "title": "Cannot inherit full-access"}, &created)
	if card, _ = bd.Card(created.ID); card.ModeID != protocol.SessionModeDefault {
		t.Fatalf("a supervised client's card on a full-access board must clamp to default, got %q", card.ModeID)
	}

	full := connectPrincipal(t, srv, presetPrincipal(t, protocol.MCPClientFull))
	call(t, full, "create_board_card", map[string]any{"projectId": "proj-1", "title": "Trusted", "mode": "full-access"}, &created)
	if card, _ = bd.Card(created.ID); card.ModeID != protocol.SessionModeFullAccess {
		t.Fatalf("a full access client keeps full-access, got %q", card.ModeID)
	}
}

// A session that asks must not get one that does not by way of a card that names no mode, as with create_session.
func TestACardOfASessionThatAsksAsksToo(t *testing.T) {
	srv, am, _ := newTestServer(t, protocol.DaemonConfig{})
	bd := boards.New(srv.st, boardToolOps{})
	srv.deps.Boards = bd
	for callerMode, want := range map[string]string{protocol.SessionModeDefault: protocol.SessionModeDefault, protocol.SessionModePlan: protocol.SessionModeDefault, protocol.SessionModeFullAccess: ""} {
		caller, err := am.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo", Mode: callerMode}})
		if err != nil {
			t.Fatal(err)
		}
		cs := connect(t, srv, caller.ID)
		var created boardCardView
		call(t, cs, "create_board_card", map[string]any{"projectId": "proj-1", "title": "Follow-up"}, &created)
		card, err := bd.Card(created.ID)
		if err != nil {
			t.Fatal(err)
		}
		if card.ModeID != want {
			t.Errorf("a card of a session in %s has the mode %q, want %q", callerMode, card.ModeID, want)
		}
	}
}
