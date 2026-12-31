package state

import (
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// answerAfter gives the answer to the one request of kind that ask makes only after leave ran.
func answerAfter(app *nsgotest.App, d *surfaceDaemon, kind string, ask, leave func()) {
	release := d.hold(kind)
	asked := d.times(kind)
	ask()
	app.WaitUntil(5*time.Second, func() bool { return d.times(kind) == asked+1 })
	leave()
	release()
	settleAnswers(app)
}

// Variables written for a workspace the user has left do not show as the next one's.
func TestAnswersAboutTheWorkspaceLeftAreNotTheNextOnes(t *testing.T) {
	app, s, d := startSurfaceApp(t)
	d.reply(protocol.MsgWorkspaceEnvSetReq, protocol.WorkspaceEnvResponse{Env: map[string]string{"TOKEN": "of a"}, DotEnvPath: "/a/.env"})
	s.SelectWorkspace("a")
	value := "of a"
	answerAfter(app, d, protocol.MsgWorkspaceEnvSetReq, func() { s.SaveWorkspaceEnv(protocol.Workspace{ID: "a", Cwd: "/a"}, "TOKEN", &value, false, nil) }, func() { s.SelectWorkspace("b") })
	if env, path := s.WorkspaceEnv.GetUntracked(), s.WorkspaceEnvPath.GetUntracked(); len(env) != 0 || path != "" {
		t.Errorf("b shows the variables %v of %q", env, path)
	}
}

// A side chat that took a while to start does not open over the conversation the user went to meanwhile.
func TestSlowSideChatStaysWithItsConversation(t *testing.T) {
	app, s, d := startSurfaceApp(t)
	d.reply(protocol.MsgSessionSideChatCreateReq, protocol.SideChatCreateResponse{Session: protocol.SessionSnapshot{ID: "side", WorkspaceID: "a", SideChatOf: "session-a"}})
	s.SelectWorkspace("a")
	app.Settle()
	start := func() { s.StartSideChat("session-a", "", nil) }
	answerAfter(app, d, protocol.MsgSessionSideChatCreateReq, start, func() { s.SelectWorkspace("b") })
	if id, pane := s.SideChatID.GetUntracked(), s.SplitPane.GetUntracked(); id != "" || pane == PaneSideChat {
		t.Fatalf("b shows side chat %q in pane %q", id, pane)
	}
	if s.sessionUntracked("side") == nil {
		t.Fatal("the side chat is not listed under its conversation")
	}
	s.SelectWorkspace("a")
	app.Settle()
	answerAfter(app, d, protocol.MsgSessionSideChatCreateReq, start, func() {})
	if id := s.SideChatID.GetUntracked(); id != "side" {
		t.Fatalf("the conversation the user stayed in shows side chat %q", id)
	}
}

// Sending an element picked in the browser adds its picture to what the composer already holds.
func TestDesignPickKeepsTheComposersAttachments(t *testing.T) {
	app, s, d := startSurfaceApp(t)
	s.SelectWorkspace("a")
	app.Settle()
	s.PendingAttachments.Set([]protocol.SessionAttachment{{Type: "file", Name: "notes.md", Path: "notes.md"}})
	app.Settle()
	s.NoteBrowserPick(s.AddBrowserPick(BrowserElementPick{Selector: "#save", Tag: "button", ScreenshotData: "aGk="}), "make it larger")
	if !s.SendBrowserPicks() {
		t.Fatal("nothing went out")
	}
	app.WaitUntil(5*time.Second, func() bool { return len(d.promptsTo("session-a")) == 1 })
	d.mu.Lock()
	defer d.mu.Unlock()
	if !slices.Equal(d.attached, []string{"notes.md", "design-mode.png"}) {
		t.Fatalf("the message carries %q", d.attached)
	}
}

// A message that waits for its files goes first. What was picked in the browser stays for another try, with its notes.
func TestDesignPicksStayBehindAMessageThatWaits(t *testing.T) {
	app, s, d := startSurfaceApp(t)
	s.SelectWorkspace("a")
	app.Settle()
	s.Chat.setHeld(s.Chat.ActiveDraftKey(), &HeldMessage{ComposerDraftEntry: ComposerDraftEntry{Text: "look at the file"}})
	s.BrowserDesignMode.Set(true)
	s.NoteBrowserPick(s.AddBrowserPick(BrowserElementPick{Selector: "#save", Tag: "button", ScreenshotData: "aGk="}), "make it larger")
	if s.SendBrowserPicks() {
		t.Error("the picks count as sent")
	}
	app.Settle()
	picks := s.BrowserSelectedPicks.GetUntracked()
	if len(picks) != 1 || picks[0].Note != "make it larger" || !s.BrowserDesignMode.GetUntracked() || len(s.PendingAttachments.GetUntracked()) != 0 {
		t.Errorf("%d picks are left, %d attachments wait in the composer", len(picks), len(s.PendingAttachments.GetUntracked()))
	}
	if sent := d.promptsTo("session-a"); len(sent) != 0 {
		t.Errorf("sent %q", sent)
	}
}

// A card the daemon would not move goes back to its column.
func TestCardGoesBackWhenTheDaemonDoesNotMoveIt(t *testing.T) {
	app, s, d := startSurfaceApp(t)
	s.Workspaces.Set([]protocol.Workspace{{ID: "a", Cwd: "/a", BoardStatus: protocol.BoardTodo}})
	answerAfter(app, d, protocol.MsgWorkspaceBoardStatusReq, func() { s.SetWorkspaceBoardStatus("a", protocol.BoardDone) }, func() {
		if got := s.workspaceByID("a").BoardStatus; got != protocol.BoardDone {
			t.Errorf("the card shows in %q while it moves", got)
		}
	})
	if got := s.workspaceByID("a").BoardStatus; got != protocol.BoardTodo {
		t.Fatalf("the card stays in %q", got)
	}
}

// A mode the session did not take does not stay in the composer, where the user would think it works that way.
func TestComposerShowsTheModeTheSessionKept(t *testing.T) {
	app, s, d := startSurfaceApp(t)
	s.Sessions.Set([]protocol.SessionSnapshot{{ID: "session-a", WorkspaceID: "a", Provider: "claude", Model: "opus", Mode: "bypassPermissions"}})
	s.SelectWorkspace("a")
	app.Settle()
	answerAfter(app, d, protocol.MsgUpdateSessionReq, func() { s.SelectComposerMode("plan") }, func() {})
	if got := s.ComposerMode.GetUntracked(); got != "bypassPermissions" {
		t.Fatalf("the composer shows mode %q", got)
	}
}

// What was saved for a bot the user has left does not show on the next bot's page, whose editor would write it there.
func TestBotPageShowsOnlyItsOwnBot(t *testing.T) {
	app, s, d := startSurfaceApp(t)
	b := s.Bots
	d.reply(protocol.MsgBotMemoryGetReq, protocol.BotMemorySnapshot{BotID: "one", Soul: "I am one"})
	d.reply(protocol.MsgBotAccessListReq, map[string]any{"rules": []protocol.BotAccessRule{{ID: "rule", BotID: "one"}}})
	d.reply(protocol.MsgBotSoulSetReq, protocol.BotMemorySnapshot{BotID: "one", Soul: "I am one again"})
	b.SelectBot("one")
	app.WaitUntil(5*time.Second, func() bool { return b.Memory.GetUntracked() != nil && len(b.AccessRules.GetUntracked()) == 1 })

	// The next bot's details do not load.
	d.fail("not answered", protocol.MsgBotMemoryGetReq, protocol.MsgBotAccessListReq)
	answerAfter(app, d, protocol.MsgBotSoulSetReq, func() { b.SaveSoul("one", "I am one again") }, func() { b.SelectBot("two") })
	if snap := b.Memory.GetUntracked(); snap != nil {
		t.Errorf("bot two shows the soul %q of %q", snap.Soul, snap.BotID)
	}
	if rules := b.AccessRules.GetUntracked(); len(rules) != 0 {
		t.Errorf("bot two shows the rules %+v", rules)
	}

	// The editors may still hold the text of the bot before.
	asked := d.times(protocol.MsgBotSoulSetReq)
	b.SaveSoul("two", "I am one")
	settleAnswers(app)
	if d.times(protocol.MsgBotSoulSetReq) != asked {
		t.Error("the soul of one was written over that of two")
	}
}

func TestKeepOnlyMeLeavesTheNextBotsRules(t *testing.T) {
	app, s, d := startSurfaceApp(t)
	b := s.Bots
	d.reply(protocol.MsgBotAccessOwnerOnlyReq, map[string]any{})
	b.SelectBot("one")
	settleAnswers(app)
	d.reply(protocol.MsgBotAccessListReq, map[string]any{"rules": []protocol.BotAccessRule{{ID: "rule", BotID: "two"}}})
	answerAfter(app, d, protocol.MsgBotAccessOwnerOnlyReq, func() { b.KeepOnlyMe("one") }, func() {
		b.SelectBot("two")
		app.WaitUntil(5*time.Second, func() bool { return len(b.AccessRules.GetUntracked()) == 1 })
	})
	if len(b.AccessRules.GetUntracked()) != 1 {
		t.Fatal("bot two seems to have no rules")
	}
}

// A page of the bot that was being read meanwhile still has the people who may no longer ask.
func TestKeepOnlyMeOutlivesAnOlderRead(t *testing.T) {
	app, s, d := startSurfaceApp(t)
	b := s.Bots
	d.reply(protocol.MsgBotAccessOwnerOnlyReq, map[string]any{})
	d.reply(protocol.MsgBotAccessListReq, map[string]any{"rules": []protocol.BotAccessRule{{ID: "rule", BotID: "one"}}})
	b.SelectBot("one")
	app.WaitUntil(5*time.Second, func() bool { return len(b.AccessRules.GetUntracked()) == 1 })

	// The people are read before the connectors.
	answerAfter(app, d, protocol.MsgBotConnectorListReq, func() { b.LoadBotDetails("one") }, func() {
		d.reply(protocol.MsgBotAccessListReq, map[string]any{"rules": []protocol.BotAccessRule{}})
		b.KeepOnlyMe("one")
		app.WaitUntil(5*time.Second, func() bool { return len(b.AccessRules.GetUntracked()) == 0 })
	})
	if rules := b.AccessRules.GetUntracked(); len(rules) != 0 {
		t.Fatalf("the older read brought back %+v", rules)
	}
}

func TestDeletedWorkItemLeavesTheGroupsList(t *testing.T) {
	app, s, d := startSurfaceApp(t)
	b := s.Bots
	d.reply(protocol.MsgBotItemDeleteReq, map[string]any{})
	b.SelectGroup("group")
	settleAnswers(app)
	b.GroupItems.Set([]protocol.BotItem{{ID: "gone", GroupID: "group"}, {ID: "kept", GroupID: "group"}})
	b.DeleteItem("gone")
	app.WaitUntil(5*time.Second, func() bool {
		list := b.GroupItems.GetUntracked()
		return len(list) == 1 && list[0].ID == "kept"
	})
}

// The group page's editor may still hold the shared memory of the group before.
func TestGroupMemoryIsNotSavedBeforeItIsLoaded(t *testing.T) {
	app, s, d := startSurfaceApp(t)
	b := s.Bots
	d.reply(protocol.MsgBotGroupMemorySetReq, protocol.BotGroupMemorySnapshot{GroupID: "group", SharedMemory: "ours"})
	d.fail("not answered", protocol.MsgBotGroupMemoryGetReq)
	b.SelectGroup("group")
	settleAnswers(app)
	b.SaveGroupMemory("group", "of another group")
	settleAnswers(app)
	if n := d.times(protocol.MsgBotGroupMemorySetReq); n != 0 {
		t.Fatalf("the shared memory was written over %d times", n)
	}

	b.GroupMemory.Set(&protocol.BotGroupMemorySnapshot{GroupID: "group"})
	b.SaveGroupMemory("group", "ours")
	app.WaitUntil(5*time.Second, func() bool {
		snap := b.GroupMemory.GetUntracked()
		return snap != nil && snap.SharedMemory == "ours"
	})
}

// Boards are read one after the other. A card that changed meanwhile keeps its change when the older list arrives.
func TestCardChangedWhileTheBoardsLoadStaysChanged(t *testing.T) {
	app, s, d := startSurfaceApp(t)
	d.reply(protocol.MsgBoardListReq, protocol.BoardListResponse{Boards: []protocol.Board{{ID: "one", ProjectID: "p"}}})
	d.reply(protocol.MsgBoardCardListReq, protocol.BoardCardListResponse{Cards: []protocol.BoardCard{{ID: "kept", Title: "old"}, {ID: "gone", Title: "old"}}})
	answerAfter(app, d, protocol.MsgBoardCardListReq, func() { s.Boards.Load("p") }, func() {
		s.Boards.apply(protocol.BoardChanged{BoardID: "one", Cards: []protocol.BoardCard{{ID: "kept", Title: "new"}}, DeletedCardIDs: []string{"gone"}})
	})
	if cards := s.Boards.byBoard.GetUntracked()["one"]; len(cards) != 1 || cards[0].Title != "new" {
		t.Fatalf("the board shows %+v", cards)
	}
	if n := len(s.Boards.loads); n != 0 {
		t.Fatalf("%d boards still load", n)
	}
}

func TestSideChatCreationStaysOnTheRequestingHost(t *testing.T) {
	for _, outcome := range []string{"success", "failure"} {
		t.Run(outcome, func(t *testing.T) {
			app, s, d := startSurfaceApp(t)
			const kind = protocol.MsgSessionSideChatCreateReq
			if outcome == "success" {
				d.reply(kind, protocol.SideChatCreateResponse{Session: protocol.SessionSnapshot{ID: "side", WorkspaceID: "a", SideChatOf: "session-a"}})
			} else {
				d.fail("cannot create", kind)
			}
			s.SelectWorkspace("a")
			app.Settle()
			key := s.Chat.SessionDraftKey("session-a")
			files := []protocol.SessionAttachment{{Name: "plan.md", Path: "plan.md", Type: "file"}}
			answerAfter(app, d, kind, func() { s.StartSideChat("session-a", "inspect", files) }, func() { s.ActiveHostID.Set("other") })
			if s.sessionUntracked("side") != nil || s.SideChatID.GetUntracked() != "" {
				t.Fatal("a late side chat opened or appeared on a different host")
			}
			if got := s.Chat.Draft(s.Chat.SessionDraftKey("session-a")); got.Text != "" || len(got.Attachments) != 0 {
				t.Fatal("the question reached another host's composer")
			}
			if got := s.Chat.Draft(key); outcome == "failure" && (got.Text != "/side inspect" || !slices.Equal(got.Attachments, files)) {
				t.Fatalf("original draft = %+v", got)
			}
		})
	}
}

// What the composer offers after "/" and "$" is of the workspace on screen, also when the answers about the one before come last.
func TestCompletionsAreOfTheOpenWorkspace(t *testing.T) {
	app, s, d := startSurfaceApp(t)
	offer := func(ws string) {
		d.reply(protocol.MsgListCommandsReq, []protocol.SlashCommand{{Name: "ship-" + ws, Source: "provider"}})
		d.reply(protocol.MsgSkillListReq, []protocol.AgentSkill{{ID: "user:pdf", Name: "pdf", Source: "user"}, {ID: "workspace:" + ws, Name: ws, Source: "workspace"}})
	}
	shown := func() (names []string) {
		for _, c := range s.Commands.GetUntracked() {
			names = append(names, c.Name)
		}
		for _, sk := range s.SkillsInUse() {
			names = append(names, sk.Name)
		}
		return names
	}
	shows := func(want ...string) func() bool {
		return func() bool { return slices.Equal(shown(), want) }
	}
	offer("a")
	s.SelectWorkspace("a")
	app.WaitUntil(5*time.Second, shows("ship-a", "pdf", "a"))

	kinds := []string{protocol.MsgListCommandsReq, protocol.MsgSkillListReq}
	commands, skills := d.times(kinds[0]), d.times(kinds[1])
	release := d.hold(kinds...)
	offer("b")
	s.SelectWorkspace("b")
	app.WaitUntil(5*time.Second, func() bool { return d.times(kinds[0]) > commands && d.times(kinds[1]) > skills })
	app.Settle()
	if got := shown(); slices.Contains(got, "a") {
		t.Errorf("b offers %q while its own skills are read", got)
	}
	// What is asked from here on is answered at once, before the answers about b.
	d.mu.Lock()
	for _, k := range kinds {
		delete(d.held, k)
	}
	d.mu.Unlock()
	offer("a")
	s.SelectWorkspace("a")
	app.WaitUntil(5*time.Second, shows("ship-a", "pdf", "a"))
	release()
	settleAnswers(app)
	if !shows("ship-a", "pdf", "a")() {
		t.Errorf("a offers %q after the late answers about b", shown())
	}
}
