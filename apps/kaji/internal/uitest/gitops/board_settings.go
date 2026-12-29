//go:build !js

package gitops

import (
	"context"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// BoardSettings sets a board's mode and thinking level in Kaji Desktop, gives a card a mode and a thinking level of its own, and deletes the board after the app said what goes with it: the conversation of its card stays, and the project gets an empty board on the computer and on the phone.
func BoardSettings(t *testing.T) {
	d := fixture.StartTestDaemon(t)
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	board := demoBoard(t, ctx, cl)
	saved := func() (protocol.Board, []protocol.BoardCard) {
		t.Helper()
		res, err := cl.ListBoardCards(ctx, board.ID)
		if err != nil {
			t.Fatal(err)
		}
		return res.Board, res.Cards
	}

	app := fixture.StartDesktopTestAppOn(t, d, state.BootOptions{SkipFirstRun: true})
	app.WaitFor("id:nav-fleet", 10*time.Second)
	app.Press("id:nav-fleet")
	app.WaitFor("id:fleet-tab-kanban", 5*time.Second)
	app.Press("id:fleet-tab-kanban")
	app.WaitFor("id:board-settings", 5*time.Second)
	app.Press("id:board-settings")
	app.WaitFor("id:board-mode", 5*time.Second)
	app.Press("id:board-mode")
	app.WaitFor("id:board-mode-1", 3*time.Second)
	app.Press("id:board-mode-1")
	app.WaitFor("id:board-thinking", 3*time.Second)
	app.Press("id:board-thinking")
	app.WaitFor("id:board-thinking-2 >> text:High", 3*time.Second)
	app.Press("id:board-thinking-2")
	app.Settle()
	app.Screenshot("board-settings/panel")
	app.Press("id:board-settings-save")
	app.WaitUntil(5*time.Second, func() bool { b, _ := saved(); return b.ThinkingOptionID == "high" })
	set, _ := saved()
	if set.ModeID == "" || set.Provider != "demo" || set.Model != "kaji-fast" {
		t.Fatalf("the board was saved as %+v", set)
	}

	// A card can have another mode and another thinking level than its board.
	app.Press("id:board-add-card")
	app.WaitFor("id:board-card-mode", 5*time.Second)
	app.Type("id:board-card-title", "Describe the refunds")
	app.Press("id:board-card-mode")
	app.WaitFor("id:board-card-mode-0", 3*time.Second)
	app.Press("id:board-card-mode-0")
	app.WaitFor("id:board-card-thinking", 3*time.Second)
	app.Press("id:board-card-thinking")
	app.WaitFor("id:board-card-thinking-0", 3*time.Second)
	app.Press("id:board-card-thinking-0")
	app.Settle()
	app.Screenshot("board-settings/card")
	app.Press("id:board-card-save")
	app.WaitUntil(5*time.Second, func() bool { _, cards := saved(); return len(cards) == 1 })
	_, cards := saved()
	if c := cards[0]; c.ModeID == "" || c.ModeID == set.ModeID {
		t.Fatalf("the card was saved with the mode %q beside the board's %q", c.ModeID, set.ModeID)
	}
	if c := cards[0]; c.ThinkingOptionID == "" || c.ThinkingOptionID == set.ThinkingOptionID {
		t.Fatalf("the card was saved with the thinking level %q beside the board's %q", c.ThinkingOptionID, set.ThinkingOptionID)
	}
	started, err := cl.StartBoardCard(ctx, protocol.BoardCardStartRequest{CardID: cards[0].ID})
	if err != nil {
		t.Fatal(err)
	}
	if ag, err := cl.GetSession(ctx, started.SessionID); err != nil || ag.ThinkingOption != cards[0].ThinkingOptionID {
		t.Fatalf("the card's session thinks at %q, want %q: %v", ag.ThinkingOption, cards[0].ThinkingOptionID, err)
	}

	phone := fixture.StartShellTestAppOn(t, d, state.BootOptions{SkipFirstRun: true}, nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone))
	fixture.PressMobileTab(phone, "tab-spaces")
	phone.WaitFor("id:sidebar-options", 5*time.Second)
	fixture.SidebarOption(phone, "spaces-view-board")
	phone.WaitFor("id:board-settings", 10*time.Second)

	app.Press("id:board-settings")
	app.WaitFor("id:board-delete", 5*time.Second)
	app.Press("id:board-delete")
	app.WaitFor("text:1 card goes with it. Its workspace and its conversation stay.", 3*time.Second)
	app.Settle()
	app.Screenshot("board-settings/delete")
	app.Press("id:board-delete-cancel")
	app.WaitForGone("id:board-delete-dialog", 3*time.Second)
	if b, _ := saved(); b.ID != board.ID {
		t.Fatal("the board is gone although the user said no")
	}
	app.Press("id:board-delete")
	app.WaitFor("id:board-delete-confirm", 3*time.Second)
	app.Press("id:board-delete-confirm")
	app.WaitForGone("id:board-card-"+started.ID, 10*time.Second)
	app.WaitForGone("id:board-settings-panel", 3*time.Second)
	app.WaitFor("id:board-add-card", 10*time.Second)
	phone.WaitFor("id:board-add-card", 10*time.Second)
	boards, err := cl.ListBoards(ctx, board.ProjectID)
	if err != nil || len(boards) != 1 || boards[0].ID == board.ID {
		t.Fatalf("the project's boards are %+v, %v", boards, err)
	}
	if ag, err := cl.GetSession(ctx, started.SessionID); err != nil || ag.Archived {
		t.Fatalf("the conversation of the card did not stay: %+v, %v", ag, err)
	}
}
