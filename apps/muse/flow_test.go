//go:build !js

package main

import (
	"context"
	"github.com/yldm-ai/kaji/apps/muse/internal/shell"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/desktop"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/apps/internal/uitest/focused"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestFlowDelivery(t *testing.T) {
	// Let the permission request reach the board instead of approving low-risk commands automatically.
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte("auto_approve: off\n"), 0600); err != nil {
		t.Fatal(err)
	}
	d, err := server.Start(server.Options{HomeDir: home, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cl.Close() })

	repo := filepath.Join(t.TempDir(), "payments")
	if err := os.Mkdir(repo, 0755); err != nil {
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
	if err != nil || len(boards) != 1 {
		t.Fatalf("default board: %+v %v", boards, err)
	}
	board := boards[0]
	board.Provider, board.Model = "demo", "kaji-fast"
	if board, err = cl.UpsertBoard(ctx, board); err != nil {
		t.Fatal(err)
	}
	cardNamed := func(title string) (protocol.BoardCard, bool) {
		res, err := cl.ListBoardCards(ctx, board.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range res.Cards {
			if c.Title == title {
				return c, true
			}
		}
		return protocol.BoardCard{}, false
	}

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return desktop.RootWithOptions(cx, shell.Client, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
	}, nsgotest.Size(1280, 860), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Environment(core.Environment{Locale: "en"}), fixture.EnglishStorage(nil))
	focused.Open(app, "flow")

	const wait = 8 * time.Second
	app.WaitFor("id:flow-new", wait)
	app.WaitUntil(wait, func() bool { return app.Enabled("id:flow-new") })
	app.Press("id:flow-new")
	app.WaitFor("id:board-card-form", wait)
	const title = "Add a health check endpoint"
	app.Type("id:board-card-title", title)
	app.Type("id:board-card-prompt", "Add a /healthz endpoint that reports the build version")
	app.Press("id:board-card-save")
	app.WaitForGone("id:board-card-form", wait)
	var first protocol.BoardCard
	app.WaitUntil(wait, func() bool { var ok bool; first, ok = cardNamed(title); return ok })
	app.WaitFor("id:flow-lane-todo >> id:flow-card-"+first.ID, wait)
	add := func(title, prompt string) protocol.BoardCard {
		t.Helper()
		c, err := cl.UpsertBoardCard(ctx, protocol.BoardCard{BoardID: board.ID, Title: title, Prompt: prompt})
		if err != nil {
			t.Fatal(err)
		}
		app.WaitFor("id:flow-card-"+c.ID, wait)
		return c
	}
	second := add("Document the config flags", "Document every config flag in the README")
	app.Settle()
	app.Screenshot("flow/backlog")
	app.Press("id:flow-lane-filter")
	app.Press("id:flow-only-todo")
	app.WaitForGone("id:flow-lane-in_review", wait)
	app.Type("id:flow-search", "healthz")
	app.WaitForGone("id:flow-card-"+second.ID, wait)
	app.Press("id:flow-lane-filter")
	app.Press("id:flow-only-in_review")
	app.WaitFor("id:flow-no-matches", wait)
	app.Press("id:flow-lane-filter")
	app.Press("id:flow-only-all")
	app.WaitFor("id:flow-card-"+first.ID, wait)
	if app.Exists("id:flow-card-" + second.ID) {
		t.Fatal("changing lanes cleared the search")
	}
	app.Press("id:flow-open-" + first.ID)
	app.WaitFor("id:board-card-save", wait)
	app.Press("id:board-card-save")
	app.WaitFor("id:flow-card-"+second.ID, wait)
	run := func(c protocol.BoardCard) protocol.BoardCard {
		t.Helper()
		app.Press("id:flow-start-" + c.ID)
		var result protocol.BoardCard
		app.WaitUntil(35*time.Second, func() bool { result, _ = cardNamed(c.Title); return result.Status == protocol.BoardInReview })
		if result.WorkspaceID == "" || result.SessionID == "" || result.LastMessage == "" {
			t.Fatalf("missing execution result for %s", c.Title)
		}
		app.WaitFor("id:flow-lane-in_review >> id:flow-card-"+c.ID, wait)
		return result
	}
	first = run(first)
	app.Press("id:flow-lane-filter")
	app.Press("id:flow-only-in_review")
	app.WaitFor("id:flow-card-"+first.ID, wait)
	app.WaitForGone("id:flow-card-"+second.ID, wait)
	app.Press("id:flow-lane-filter")
	app.Press("id:flow-only-all")
	app.WaitFor("id:flow-card-"+second.ID, wait)
	second = run(second)
	if first.SessionID == second.SessionID || first.WorkspaceID == second.WorkspaceID {
		t.Fatal("tasks shared a session or workspace")
	}
	app.Press("id:flow-open-" + first.ID)
	app.WaitFor("id:session-conversation >> text:/Analysis for/ >> nth=0", wait)
	app.WaitFor("id:flow-changes", wait)
	app.Settle()
	app.Screenshot("flow/detail")
	app.Press("id:flow-changes")
	app.WaitFor("id:pane-diff", wait)
	app.Press("id:flow-changes")
	app.WaitFor("id:session-composer", wait)
	app.Type("id:flow-feedback", "Verify the status code")
	app.WaitUntil(wait, func() bool { return !app.Enabled("id:flow-accept") })
	app.Press("id:flow-back")
	focused.Open(app, "chat")
	focused.Open(app, "flow")
	app.WaitFor("id:flow-open-"+second.ID, wait)
	app.Press("id:flow-open-" + second.ID)
	app.WaitFor("id:flow-feedback", wait)
	if app.Find("id:flow-feedback").Text != "" {
		t.Fatal("another card inherited the review")
	}
	app.Press("id:flow-back")
	app.WaitFor("id:flow-open-"+first.ID, wait)
	app.Press("id:flow-open-" + first.ID)
	app.WaitFor("id:flow-feedback", wait)
	app.Key("mod+,")
	app.Settle()
	app.Screenshot("flow/settings")
	app.WaitFor("id:btn-settings-back", wait)
	app.Press("id:btn-settings-back")
	app.WaitFor("id:flow-feedback", wait)
	if app.Find("id:flow-feedback").Text != "Verify the status code" || app.Enabled("id:flow-accept") {
		t.Fatal("lost the first card's pending review")
	}
	app.Press("id:flow-revise")
	app.WaitUntil(30*time.Second, func() bool {
		c, _ := cardNamed(title)
		return c.Status == protocol.BoardInReview && c.SessionID == first.SessionID && strings.Contains(c.LastMessage, "Verify the status code")
	})
	app.WaitFor("id:flow-accept", wait)
	app.Press("id:flow-accept")
	app.WaitUntil(wait, func() bool { c, _ := cardNamed(title); return c.Status == protocol.BoardDone })
	app.Press("id:flow-back")
	app.WaitFor("id:flow-lane-done >> id:flow-card-"+first.ID, wait)
	app.WaitFor("id:flow-lane-in_review >> id:flow-card-"+second.ID, wait)
	add("Normalize invoice totals", "Keep the same rounding rule across currencies")
	add("Retry interrupted transfers", "Cover duplicate transfers in integration tests")
	pending := add("Verify release scripts", "Run shell verification with permission")
	app.Press("id:flow-start-" + pending.ID)
	app.WaitFor("id:flow-lane-attention >> id:flow-card-"+pending.ID, 30*time.Second)
	app.Settle()
	app.Screenshot("flow/delivery")
	app.Press("id:flow-open-" + pending.ID)
	app.WaitFor("id:attention-slot >> id:perm-allow-once", wait)
	app.Advance(state.CardGuard)
	app.Press("id:perm-allow-once")
	app.WaitForGone("id:permission-card", wait)
	app.Press("id:flow-back")
	app.WaitFor("id:flow-lane-in_review >> id:flow-card-"+pending.ID, 30*time.Second)
	app.Press("id:flow-plan")
	app.WaitFor("id:flow-goal", wait)
	app.Key("escape")
	app.WaitForGone("id:flow-planner", wait)
}

// A restart of the daemon replaces the connection while the planner is open.
func TestPlannerWorksAfterReconnect(t *testing.T) {
	d := fixture.StartTestDaemon(t)
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	repo := t.TempDir()
	fixture.RunGitT(t, repo, "init", "-b", "main")
	fixture.RunGitT(t, repo, "commit", "--allow-empty", "-m", "initial")
	if _, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: repo, Name: "payments"}); err != nil {
		t.Fatal(err)
	}
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{Client: shell.Client.Client, DaemonURL: d.WSURL(), SkipFirstRun: true})
		return desktop.Root{Client: shell.Client, App: st}
	}, nsgotest.Size(1280, 860), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Environment(core.Environment{Locale: "en"}), fixture.EnglishStorage(nil))
	focused.Open(app, "flow")

	const wait = 10 * time.Second
	app.WaitFor("id:flow-plan", wait)
	app.WaitUntil(wait, func() bool { return app.Enabled("id:flow-plan") })
	app.Press("id:flow-plan")
	app.WaitFor("id:flow-goal", wait)
	app.Type("id:flow-goal", "Report the build version")

	lost := st.Client()
	app.Post(st.Reconnect)
	app.WaitUntil(20*time.Second, func() bool {
		now := st.Client()
		return now != nil && now != lost && !lost.Connected()
	})
	app.WaitFor("id:flow-generate", wait)
	app.Press("id:flow-generate")
	// The goal is still there, and the plan or the reason why there is none answers the press.
	app.WaitUntil(30*time.Second, func() bool {
		return app.Exists("id:flow-create-selected") || app.Exists("id:flow-generate >> text:Try again")
	})
}

func TestLiveFlowDelivery(t *testing.T) {
	a := focused.Live(t, shell.Client, "flow")
	prompt, value := a.FileChallenge(t)
	ctx := t.Context()
	boards, err := a.Client.ListBoards(ctx, a.Workspace.ProjectID)
	if err != nil || len(boards) != 1 {
		t.Fatalf("default board: %v", err)
	}
	board := boards[0]
	board.Provider, board.Model = "codex", ""
	if _, err := a.Client.UpsertBoard(ctx, board); err != nil {
		t.Fatal(err)
	}
	const wait = 30 * time.Second
	a.WaitFor("id:flow-new", wait)
	a.WaitUntil(wait, func() bool { return a.Enabled("id:flow-new") })
	a.Press("id:flow-new")
	a.WaitFor("id:board-card-form", wait)
	a.Type("id:board-card-title", "Verify the release identifier")
	a.Type("id:board-card-prompt", prompt)
	a.Press("id:board-card-save")
	a.WaitForGone("id:board-card-form", wait)
	var card protocol.BoardCard
	read := func() bool {
		cards, err := a.Client.ListBoardCards(ctx, board.ID)
		if err != nil {
			t.Fatal(err)
		}
		if len(cards.Cards) != 1 {
			return false
		}
		card = cards.Cards[0]
		if card.Error != "" {
			t.Fatal(card.Error)
		}
		return true
	}
	a.WaitUntil(wait, read)
	plan := protocol.BoardPublication{Channel: "Release notes", PlannedAt: "2030-04-10T00:30:00Z"}
	if _, err := a.Client.EditPublication(ctx, card, &plan); err != nil {
		t.Fatal(err)
	}
	a.WaitFor("id:flow-start-"+card.ID, wait)
	a.Press("id:flow-start-" + card.ID)
	result := a.WaitForReply(t, value)
	a.WaitUntil(wait, func() bool { return read() && card.Status == protocol.BoardInReview })
	if card.Publication == nil || *card.Publication != plan {
		t.Fatal("running a task discarded or published its plan")
	}
	if result.ID != card.SessionID || card.WorkspaceID == a.Workspace.ID || result.WorkspaceID != card.WorkspaceID {
		t.Fatal("card did not run in its own checkout")
	}
	a.Press("id:flow-open-" + card.ID)
	a.WaitFor("id:session-conversation >> text:/"+value+"/ >> nth=0", wait)
	a.WaitFor("id:flow-accept", wait)
	a.Press("id:flow-accept")
	a.WaitUntil(wait, func() bool { return read() && card.Status == protocol.BoardDone })
}

func TestMusePublishing(t *testing.T) {
	a := focused.Start(t, shell.Client, "flow", false)
	const wait = 15 * time.Second
	boards, err := a.Client.ListBoards(t.Context(), a.Workspace.ProjectID)
	if err != nil || len(boards) == 0 {
		t.Fatalf("boards: %v", err)
	}
	card, err := a.Client.UpsertBoardCard(t.Context(), protocol.BoardCard{BoardID: boards[0].ID, Title: "April product update"})
	if err != nil {
		t.Fatal(err)
	}
	a.WaitFor("id:flow-card-"+card.ID, wait)
	a.Press("id:publishing")
	open := func() {
		a.WaitFor("id:publication-"+card.ID, wait)
		a.Press("id:publication-" + card.ID)
		a.WaitFor("id:pub-channel", wait)
	}
	open()
	a.Type("id:pub-channel", "Newsletter")
	a.Type("id:pub-time", "2030-02-30 12:00")
	a.Press("id:pub-save")
	a.WaitFor("text:Enter local time as YYYY-MM-DD HH:mm", wait)
	a.Clear("id:pub-time")
	a.Type("id:pub-time", "2030-04-10 09:30")
	a.Type("id:pub-assets", "https://example.org/cover")
	a.Press("id:pub-save")
	a.WaitFor("id:publication-"+card.ID+" >> text:Newsletter", wait)
	a.Settle()
	a.Screenshot("publishing/plan")
	a.WaitFor("id:pub-filter", wait)
	filter := func(option string) {
		a.Press("id:pub-filter")
		a.WaitFor("id:pub-"+option, wait)
		a.Press("id:pub-" + option)
		a.Settle()
	}
	filter("due")
	a.WaitForGone("id:publication-"+card.ID, wait)
	if a.Enabled("id:pub-export") {
		t.Fatal("can export an empty selection")
	}
	filter("planned")
	a.WaitFor("id:publication-"+card.ID, wait)
	focused.Open(a.App, "inbox")
	focused.Open(a.App, "flow")
	a.WaitFor("id:publication-"+card.ID, wait)
	a.Type("id:flow-search", "unlisted")
	a.WaitForGone("id:publication-"+card.ID, wait)
	a.Clear("id:flow-search")
	a.Type("id:flow-search", "newsletter")
	a.Resize(shell.Client.Limits.MinWidth, shell.Client.Limits.MinHeight)
	open()
	a.Settle()
	for _, id := range []string{"pub-channel", "pub-save", "pub-cancel"} {
		frame := a.Find("id:" + id).WindowFrame()
		if frame.Size.Width <= 0 || frame.Size.Height <= 0 || frame.Origin.Y < 0 || frame.Origin.Y+frame.Size.Height > shell.Client.Limits.MinHeight {
			t.Fatalf("%s outside minimum window: %v", id, frame)
		}
	}
	if a.Find("id:pub-time").Text != "2030-04-10 09:30" {
		t.Fatal("lost planned time")
	}
	a.Type("id:pub-link", "https://example.org/april")
	a.Type("id:pub-views", "1200")
	a.Type("id:pub-conversions", "42")
	a.Type("id:pub-notes", "Compare subject lines")
	a.Settle()
	a.Screenshot("publishing/results")
	a.Press("id:pub-save")
	a.WaitFor("id:publication-"+card.ID+" >> text:Published", wait)
	a.WaitFor("id:publication-"+card.ID+" >> text:/Views +1200 +Conversions +42/", wait)
	res, err := a.Client.ListBoardCards(t.Context(), boards[0].ID)
	if err != nil || len(res.Cards) != 1 {
		t.Fatalf("cards: %+v, %v", res, err)
	}
	c := res.Cards[0]
	if c.Status != protocol.BoardTodo || c.Publication == nil || c.Publication.Views != "1200" || c.Publication.Conversions != "42" || c.Publication.Assets != "https://example.org/cover" || c.Publication.Notes != "Compare subject lines" {
		t.Fatalf("publication: %+v", c)
	}
	a.Clear("id:flow-search")
	a.WaitForGone("id:pub-dialog", wait)
	open()
	a.Press("id:pub-remove")
	a.WaitFor("text:Confirm removal", wait)
	a.Press("id:pub-remove")
	a.WaitFor("id:publication-"+card.ID+" >> text:Unscheduled", wait)
	res, err = a.Client.ListBoardCards(t.Context(), boards[0].ID)
	if err != nil || len(res.Cards) != 1 || res.Cards[0].Publication != nil {
		t.Fatalf("clear plan: %+v %v", res, err)
	}
	filter("draft")
	a.WaitFor("id:publication-"+card.ID, wait)
	filter("all")
}

func TestMusePublicationReport(t *testing.T) {
	a := focused.Start(t, shell.Client, "flow", false)
	const wait = 15 * time.Second
	boards, err := a.Client.ListBoards(t.Context(), a.Workspace.ProjectID)
	if err != nil || len(boards) == 0 {
		t.Fatalf("boards: %v", err)
	}
	add := func(title string, p protocol.BoardPublication) string {
		t.Helper()
		card, err := a.Client.UpsertBoardCard(t.Context(), protocol.BoardCard{BoardID: boards[0].ID, Title: title})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := a.Client.EditPublication(t.Context(), card, &p); err != nil {
			t.Fatal(err)
		}
		return "id:publication-" + card.ID
	}
	first := add("April recap", protocol.BoardPublication{Channel: "Newsletter", LiveURL: "https://example.org/news", Views: "1200", Conversions: "0"})
	second := add("April video", protocol.BoardPublication{Channel: "Video", LiveURL: "https://example.org/video", Views: "300", Conversions: "5"})
	late := add("April digest", protocol.BoardPublication{Channel: "Newsletter", PlannedAt: "2020-04-01T00:00:00Z"})
	a.WaitFor("id:publishing", wait)
	a.Press("id:publishing")
	a.WaitFor(late+" >> text:Due", wait)
	a.WaitFor("id:pub-totals", wait)
	a.WaitFor("text:Views  1500     Conversions  5", wait)
	a.Press("id:pub-filter")
	a.WaitFor("id:pub-published", wait)
	a.Press("id:pub-published")
	a.WaitForGone(late, wait)
	a.WaitFor(second, wait)
	a.Type("id:flow-search", "newsletter")
	a.WaitForGone(second, wait)
	a.WaitFor(first, wait)
	a.WaitFor(first+" >> text:/Views +1200 +Conversions +0/", wait)
	a.WaitForGone("id:pub-totals", wait)
	a.Settle()
	a.Screenshot("publishing/filtered")
	switch nsgotest.Target() {
	case "", "macos", "windows", "linux":
		path := filepath.Join(t.TempDir(), "report.csv")
		a.SaveFile = func(nsgotest.FileSave) string { return path }
		a.Press("id:pub-export")
		a.WaitUntil(wait, func() bool {
			data, err := os.ReadFile(path)
			return err == nil && strings.Contains(string(data), "April recap")
		})
		data, err := os.ReadFile(path)
		if err != nil || len(a.Saves) != 1 || a.Saves[0].MIME != "text/csv" || strings.Contains(string(data), "April video") || strings.Contains(string(data), "April digest") || !strings.Contains(string(data), ",1200,0,") {
			t.Fatalf("invalid filtered export: %v, %q", err, data)
		}
	}
	a.Press("id:flow-new")
	a.WaitFor("id:board-card-title", wait)
	a.Type("id:board-card-title", "May campaign")
	a.Type("id:board-card-prompt", "Outline the launch")
	a.Press("id:board-card-save")
	a.WaitFor("text:May campaign", wait)
	a.WaitFor(late, wait)
}

func TestMusePublicationDraft(t *testing.T) {
	a := focused.Start(t, shell.Client, "flow", false)
	const wait = 15 * time.Second
	boards, err := a.Client.ListBoards(t.Context(), a.Workspace.ProjectID)
	if err != nil || len(boards) == 0 {
		t.Fatalf("boards: %v", err)
	}
	add := func(title string) protocol.BoardCard {
		t.Helper()
		card, err := a.Client.UpsertBoardCard(t.Context(), protocol.BoardCard{BoardID: boards[0].ID, Title: title})
		if err != nil {
			t.Fatal(err)
		}
		return card
	}
	first, second := add("May newsletter"), add("June newsletter")
	a.WaitFor("id:flow-card-"+second.ID, wait)
	a.Press("id:publishing")
	open := func(card protocol.BoardCard) {
		a.WaitFor("id:publication-"+card.ID, wait)
		a.Press("id:publication-" + card.ID)
		a.WaitFor("id:pub-channel", wait)
	}
	open(first)
	a.Type("id:pub-channel", "Newsletter")
	a.Type("id:pub-time", "2031-05-")
	a.Type("id:pub-notes", "Check the launch date")
	a.Key("escape")
	a.WaitForGone("id:pub-dialog", wait)
	a.Settle()
	a.Screenshot("publishing/plans")
	a.WaitFor("id:publication-"+first.ID+" >> text:Draft", wait)
	open(second)
	if a.Find("id:pub-notes").Text != "" {
		t.Fatal("a draft reached another card")
	}
	a.Press("id:pub-cancel")
	a.WaitForGone("id:pub-dialog", wait)
	focused.Open(a.App, "inbox")
	focused.Open(a.App, "flow")
	open(first)
	a.Settle()
	a.Screenshot("publishing/recovered")
	if a.Find("id:pub-channel").Text != "Newsletter" || a.Find("id:pub-time").Text != "2031-05-" || a.Find("id:pub-notes").Text != "Check the launch date" {
		t.Fatal("closing the editor lost an unfinished publication")
	}
	a.Press("id:pub-cancel")
	a.WaitForGone("id:pub-dialog", wait)
	a.WaitForGone("id:publication-"+first.ID+" >> text:Draft", wait)
	open(first)
	if a.Find("id:pub-channel").Text != "" || a.Find("id:pub-notes").Text != "" {
		t.Fatal("explicitly discarded draft was restored")
	}
}

func TestMuseConcurrentPublication(t *testing.T) {
	a := focused.Start(t, shell.Client, "flow", false)
	const wait = 15 * time.Second
	ctx := t.Context()
	boards, err := a.Client.ListBoards(ctx, a.Workspace.ProjectID)
	if err != nil || len(boards) == 0 {
		t.Fatalf("boards: %v", err)
	}
	card, err := a.Client.UpsertBoardCard(ctx, protocol.BoardCard{BoardID: boards[0].ID, Title: "May newsletter"})
	if err != nil {
		t.Fatal(err)
	}
	row := "id:publication-" + card.ID
	edit := func(channel, notes string) {
		t.Helper()
		card, err = a.Client.EditPublication(ctx, card, &protocol.BoardPublication{Channel: channel, Notes: notes})
		if err != nil {
			t.Fatal(err)
		}
		a.WaitFor(row+" >> text:"+channel, wait)
	}
	open := func() {
		t.Helper()
		a.Press(row)
		a.WaitFor("id:pub-notes", wait)
	}
	leave := func() {
		a.Key("escape")
		a.WaitForGone("id:pub-dialog", wait)
	}
	a.WaitFor("id:flow-card-"+card.ID, wait)
	a.Press("id:publishing")
	edit("Weekly", "")
	open()
	a.Type("id:pub-notes", "Recheck links")
	leave()
	edit("Monthly", "")
	open()
	a.Press("id:pub-save")
	a.WaitForGone("id:pub-dialog", wait)
	list, err := a.Client.ListBoardCards(ctx, boards[0].ID)
	if err != nil || len(list.Cards) != 1 {
		t.Fatalf("cards: %v", err)
	}
	card = list.Cards[0]
	if p := card.Publication; p == nil || p.Channel != "Monthly" || p.Notes != "Recheck links" {
		t.Fatalf("lost independent edit: %+v", p)
	}
	open()
	a.Clear("id:pub-notes")
	a.Type("id:pub-notes", "Plan next issue")
	leave()
	edit("Digest", "Approved for publication")
	open()
	a.Press("id:pub-save")
	a.WaitFor("id:pub-cancel >> text:Reload", wait)
	if a.Enabled("id:pub-save") || a.Find("id:pub-notes").Text != "Plan next issue" {
		t.Fatal("the conflict did not protect the draft")
	}
	a.Settle()
	a.Screenshot("publishing/conflict")
	a.Press("id:pub-cancel")
	a.WaitUntil(wait, func() bool {
		return a.Exists("id:pub-notes") && a.Find("id:pub-notes").Text == "Approved for publication"
	})
	if a.Find("id:pub-channel").Text != "Digest" {
		t.Fatal("reload lost the latest channel")
	}
}
