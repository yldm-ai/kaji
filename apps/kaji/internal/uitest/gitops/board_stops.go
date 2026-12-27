//go:build !js

package gitops

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// demoBoard adds a small repository as a project and returns its board, whose cards run on the demo agent.
func demoBoard(t *testing.T, ctx context.Context, cl *client.Client) protocol.Board {
	t.Helper()
	repo := filepath.Join(t.TempDir(), "payments")
	if err := os.Mkdir(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	fixture.RunGitT(t, repo, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("# Payments service\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fixture.RunGitT(t, repo, "add", "-A")
	fixture.RunGitT(t, repo, "commit", "-m", "initial")
	proj, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: repo, Name: "payments"})
	if err != nil {
		t.Fatal(err)
	}
	boards, err := cl.ListBoards(ctx, proj.ID)
	if err != nil {
		t.Fatal(err)
	}
	board := boards[0]
	board.Provider, board.Model = "demo", "kaji-fast"
	if board, err = cl.UpsertBoard(ctx, board); err != nil {
		t.Fatal(err)
	}
	return board
}

// BoardStopsAndStartsAgain lets auto-run fail with two cards in Kaji Desktop: the board says that and why it stopped and leaves the third card alone, a repaired card starts again from its button, and with that auto-run goes on.
func BoardStopsAndStartsAgain(t *testing.T) {
	d := fixture.StartTestDaemon(t)
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	board := demoBoard(t, ctx, cl)
	add := func(title, prompt string) string {
		t.Helper()
		c, err := cl.UpsertBoardCard(ctx, protocol.BoardCard{BoardID: board.ID, Title: title, Prompt: prompt})
		if err != nil {
			t.Fatal(err)
		}
		return c.ID
	}
	card := func(id string) protocol.BoardCard {
		t.Helper()
		res, err := cl.ListBoardCards(ctx, board.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range res.Cards {
			if c.ID == id {
				return c
			}
		}
		t.Fatalf("card %s is gone", id)
		return protocol.BoardCard{}
	}
	// The demo agent refuses the first two prompts.
	first := add("Round amounts", "Round the amounts without the fast model")
	second := add("Name the currency", "Name the currency without the fast model")
	third := add("Describe the refunds", "Describe the refunds in the README")
	if _, err := cl.SetBoardAutoRun(ctx, board.ID, true, 1); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{first, second} {
		for card(id).Error == "" {
			if ctx.Err() != nil {
				t.Fatalf("the card did not fail: %+v", card(id))
			}
			time.Sleep(50 * time.Millisecond)
		}
	}

	app := fixture.StartDesktopTestAppOn(t, d, state.BootOptions{SkipFirstRun: true})
	app.WaitFor("id:nav-fleet", 10*time.Second)
	app.Press("id:nav-fleet")
	app.WaitFor("id:fleet-tab-kanban", 5*time.Second)
	app.Press("id:fleet-tab-kanban")
	if v := app.WaitFor("id:board-stopped", 10*time.Second); v.Text != "stopped after two failures" {
		t.Fatalf("the board says %q", v.Text)
	}
	for _, id := range []string{first, second} {
		app.WaitFor("id:board-card-"+id+" >> text:/^API Error: 403/", 5*time.Second)
		app.WaitFor("id:board-card-start-again-"+id, 5*time.Second)
	}
	app.Settle()
	app.Screenshot("board-stops/stopped")
	if c := card(third); c.Started() {
		t.Fatalf("auto-run went on after it stopped: %+v", c)
	}

	// The user repairs the prompt and starts the card again.
	app.Press("id:board-card-menu-" + first)
	app.WaitFor("id:board-card-edit-"+first, 3*time.Second)
	app.Press("id:board-card-edit-" + first)
	app.WaitFor("id:board-card-prompt", 3*time.Second)
	app.Clear("id:board-card-prompt")
	app.Type("id:board-card-prompt", "Round the amounts to two digits")
	app.Press("id:board-card-save")
	app.WaitForGone("id:board-card-form", 5*time.Second)
	app.WaitUntil(5*time.Second, func() bool { return card(first).Prompt == "Round the amounts to two digits" })
	app.Press("id:board-card-start-again-" + first)
	app.WaitFor("id:kanban-col-in_review >> id:board-card-"+first, 30*time.Second)
	if c := card(first); c.Error != "" {
		t.Errorf("the card still says %q", c.Error)
	}

	// Now that something works, auto-run takes up the rest by itself.
	app.WaitForGone("id:board-stopped", 5*time.Second)
	app.WaitFor("id:kanban-col-in_review >> id:board-card-"+third, 45*time.Second)
	app.Settle()
	app.Screenshot("board-stops/goes-on")
	if c := card(second); c.Status != protocol.BoardInProgress || c.Error == "" {
		t.Errorf("auto-run touched the card that waits for the user: %+v", c)
	}
}
