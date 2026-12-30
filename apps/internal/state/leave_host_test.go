//go:build !js

package state

import (
	"context"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// startAwayPhone is a phone whose first computer does not answer.
func startAwayPhone(t *testing.T) (*AppState, *nsgotest.App) {
	t.Helper()
	var s *AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		return core.View{}
	}, nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone), nsgotest.Storage(map[string]string{}), nsgotest.Secrets(map[string]string{}))
	// The dial of the start runs on its own goroutine, and one that a test asks for before it began would be replaced by it.
	app.WaitUntil(20*time.Second, func() bool { return s.dialed.GetUntracked().ID != "" })
	return s, app
}

// A try that comes due as the user turns to another computer does not take the app back.
func TestARetryDoesNotReplaceALaterDial(t *testing.T) {
	s, app := startAwayPhone(t)
	first := HostEntry{ID: "first", Name: "first", URL: "ws://127.0.0.1:1/ws"}
	s.ConnectHost(first)
	s.mu.Lock()
	seq := s.reconnectSeq
	s.mu.Unlock()
	s.ConnectHost(HostEntry{ID: "second", Name: "second", URL: "ws://127.0.0.1:1/ws"})
	s.dialHost(first, 1, seq)
	app.Settle()
	if got := s.ActiveHostID.GetUntracked(); got != "second" {
		t.Fatalf("the app is on %q", got)
	}
}

// TestQuestionsAboutPromptsStayWithTheirComputer has two computers with a prompt of the same name. What was asked about the one of the first must not delete or replace the one of the second, and the first one's prompts are not offered while the app is on its way to another computer.
func TestQuestionsAboutPromptsStayWithTheirComputer(t *testing.T) {
	first, firstOwner := startPairingDaemon(t)
	second, secondOwner := startPairingDaemon(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	save := func(cl *client.Client, body string) {
		t.Helper()
		if _, err := cl.UpsertPrompt(ctx, protocol.SavedPrompt{Name: "deploy", Title: "Deploy", Body: body}); err != nil {
			t.Fatal(err)
		}
	}
	save(firstOwner, "Deploy the shop.")
	save(secondOwner, "Deploy the blog.")
	file, err := firstOwner.ExportPrompt(ctx, "deploy", "")
	if err != nil {
		t.Fatal(err)
	}
	kept := func() bool {
		list, err := secondOwner.ListPrompts(ctx, "")
		if err != nil {
			t.Fatal(err)
		}
		for _, sp := range list.Prompts {
			if sp.Name == "deploy" {
				return sp.Body == "Deploy the blog."
			}
		}
		return false
	}
	if !kept() {
		t.Fatal("the second computer does not have its prompt")
	}

	s, app := startAwayPhone(t)
	visit := func(id, url string) {
		t.Helper()
		// Without a new connection a visit to the computer on screen would end before it began, and its dial replace the next one.
		before := s.ConnGen.GetUntracked()
		go s.ConnectHost(HostEntry{ID: id, Name: id, URL: url})
		app.WaitUntil(20*time.Second, func() bool {
			_, has := s.Prompts.Find("deploy")
			return s.ConnGen.GetUntracked() > before && s.ActiveHostID.GetUntracked() == id && s.ConnStatus.GetUntracked() == "connected" && has
		})
		app.Settle()
	}
	for name, question := range map[string]struct{ ask, answer func() }{
		"delete": {func() {
			sp, _ := s.Prompts.Find("deploy")
			s.Prompts.PendingDelete.Set(&sp)
		}, s.Prompts.ConfirmDelete},
		"replace": {func() {
			s.Prompts.Replacing.Set(&PromptImport{Files: []protocol.PromptFile{file}, Conflicts: []string{"deploy"}})
		}, s.Prompts.ConfirmReplace},
	} {
		save(secondOwner, "Deploy the blog.")
		visit("first", first.WSURL())
		app.Post(question.ask)
		app.Settle()
		visit("second", second.WSURL())
		app.Post(question.answer)
		for range 10 {
			app.Settle()
			if !kept() {
				t.Errorf("%s: the answer changed the prompt of the second computer", name)
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
	}

	// The app is still on the second computer.
	save(secondOwner, "Deploy the blog.")
	app.WaitUntil(20*time.Second, func() bool {
		_, has := s.Prompts.Find("deploy")
		return s.ActiveHostID.GetUntracked() == "second" && has
	})
	app.Post(func() {
		sp, _ := s.Prompts.Find("deploy")
		s.Prompts.Form.Set(&PromptForm{Prompt: sp})
	})
	app.Settle()
	go s.ConnectHost(HostEntry{ID: "gone", Name: "gone", URL: "ws://127.0.0.1:1/ws"})
	app.WaitUntil(20*time.Second, func() bool { return s.ActiveHostID.GetUntracked() == "gone" })
	app.Settle()
	if _, has := s.Prompts.Find("deploy"); has || s.Prompts.Form.GetUntracked() != nil {
		t.Error("a computer that has not answered offers the prompts of the one before")
	}
}

// TestThePromptEditorSavesOnItsComputer edits a prompt of one computer while the app goes on to another one, which has a prompt of the same name.
func TestThePromptEditorSavesOnItsComputer(t *testing.T) {
	first, firstOwner := startPairingDaemon(t)
	second, secondOwner := startPairingDaemon(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	bodyOn := func(cl *client.Client) string {
		t.Helper()
		list, err := cl.ListPrompts(ctx, "")
		if err != nil {
			t.Fatal(err)
		}
		for _, sp := range list.Prompts {
			if sp.Name == "deploy" {
				return sp.Body
			}
		}
		return ""
	}
	for cl, body := range map[*client.Client]string{firstOwner: "Deploy the shop.", secondOwner: "Deploy the blog."} {
		if _, err := cl.UpsertPrompt(ctx, protocol.SavedPrompt{Name: "deploy", Title: "Deploy", Body: body}); err != nil {
			t.Fatal(err)
		}
	}
	s, app := startAwayPhone(t)
	visit := func(id, url string) {
		t.Helper()
		// Without a new connection a visit to the computer on screen would end before it began, and its dial replace the next one.
		before := s.ConnGen.GetUntracked()
		go s.ConnectHost(HostEntry{ID: id, Name: id, URL: url})
		app.WaitUntil(20*time.Second, func() bool {
			_, has := s.Prompts.Find("deploy")
			return s.ConnGen.GetUntracked() > before && s.ActiveHostID.GetUntracked() == id && s.ConnStatus.GetUntracked() == "connected" && has
		})
		app.Settle()
	}
	var edited protocol.SavedPrompt
	save := func() error {
		t.Helper()
		var err error
		answered := false
		app.Post(func() { s.Prompts.Save(edited, func(e error) { err, answered = e, true }) })
		app.WaitUntil(20*time.Second, func() bool { return answered })
		app.Settle()
		return err
	}

	visit("first", first.WSURL())
	app.Post(func() {
		sp, _ := s.Prompts.Find("deploy")
		s.Prompts.OpenEditor(sp)
		edited = sp
		edited.Body = "Deploy the shop and the docs."
	})
	app.Settle()
	visit("second", second.WSURL())
	if err := save(); err == nil {
		t.Error("the editor says nothing about a prompt it did not save")
	}
	if got := bodyOn(secondOwner); got != "Deploy the blog." {
		t.Errorf("the second computer now has %q", got)
	}
	if got := bodyOn(firstOwner); got != "Deploy the shop." {
		t.Errorf("the first computer now has %q", got)
	}
	if s.Prompts.Editor.GetUntracked() == nil {
		t.Fatal("the editor is closed, and what was typed is gone")
	}
	visit("first", first.WSURL())
	if err := save(); err != nil {
		t.Errorf("back on its computer: %v", err)
	}
	if got := bodyOn(firstOwner); got != edited.Body || s.Prompts.Editor.GetUntracked() != nil {
		t.Errorf("back on its computer the prompt is %q, the editor %+v", got, s.Prompts.Editor.GetUntracked())
	}
}

// TestALateFailureStaysWithItsComputer has a prompt fail after the app went on to another computer, on a start page as empty as the first one's.
func TestALateFailureStaysWithItsComputer(t *testing.T) {
	s, app := startAwayPhone(t)
	visit := func(id string) {
		t.Helper()
		go s.ConnectHost(HostEntry{ID: id, Name: id, URL: "ws://127.0.0.1:1/ws"})
		app.WaitUntil(20*time.Second, func() bool { return s.ActiveHostID.GetUntracked() == id })
		app.Settle()
	}
	visit("first")
	form := PromptForm{Prompt: protocol.SavedPrompt{Name: "deploy", Fields: []protocol.PromptField{{Name: "where"}}}, draftKey: s.Chat.ActiveDraftKey()}
	visit("second")
	app.Post(func() { s.Prompts.failed(form, "gone") })
	app.Settle()
	if s.Prompts.Form.GetUntracked() != nil {
		t.Error("the form of the last computer opens on this one")
	}
	visit("first")
	app.Post(func() { s.Prompts.failed(form, "gone") })
	app.Settle()
	if s.Prompts.Form.GetUntracked() == nil {
		t.Error("what was filled in does not come back on its computer")
	}
}

// TestATopicIsRenamedOnItsComputer leaves a computer with the dialog for the name of a topic open, whose answer would rename the topic of that name on the next one.
func TestATopicIsRenamedOnItsComputer(t *testing.T) {
	s, app := startAwayPhone(t)
	app.Post(func() { s.Topics.Edit.Set(&TopicEdit{Topic: "Taxes"}) })
	app.Settle()
	go s.ConnectHost(HostEntry{ID: "other", Name: "other", URL: "ws://127.0.0.1:1/ws"})
	app.WaitUntil(20*time.Second, func() bool { return s.ActiveHostID.GetUntracked() == "other" })
	app.Settle()
	if edit := s.Topics.Edit.GetUntracked(); edit != nil {
		t.Errorf("the dialog is still open for %+v", edit)
	}
}

// TestABotIsImportedOnTheComputerThatFoundIt leaves a computer whose folder was read for an import, which would then start on the next one.
func TestABotIsImportedOnTheComputerThatFoundIt(t *testing.T) {
	s, app := startAwayPhone(t)
	app.Post(func() { s.Bots.ImportPlan.Set(&protocol.BotImportPlan{}) })
	app.Settle()
	go s.ConnectHost(HostEntry{ID: "other", Name: "other", URL: "ws://127.0.0.1:1/ws"})
	app.WaitUntil(20*time.Second, func() bool { return s.ActiveHostID.GetUntracked() == "other" })
	app.Settle()
	if s.Bots.ImportPlan.GetUntracked() != nil {
		t.Error("the bot found on the last computer can be imported on this one")
	}
}

// TestAComputerThatStillCountsIsNotNamedAsLeftOut has two computers that do not answer. The quotas of one were read before and stay among the cards, so only the other is missing.
func TestAComputerThatStillCountsIsNotNamedAsLeftOut(t *testing.T) {
	s, app := startAwayPhone(t)
	fleet := s.Resources.Fleet
	app.Post(func() {
		s.RemoteSessions.Set(map[string]RemoteHost{
			"attic":  {ID: "attic", Name: "Attic", ServerID: "kaji-attic", Hub: true, Status: RemoteOnline},
			"studio": {ID: "studio", Name: "Studio", ServerID: "kaji-studio", Hub: true, Status: RemoteOnline},
		})
		fleet.Host.Set(UsageAllHosts)
		fleet.snapshots.Set(map[string][]protocol.UsageSnapshot{"studio": {{Provider: "claude", Status: "ok", Sessions: 3}}})
		fleet.Refresh(false)
	})
	app.WaitUntil(20*time.Second, func() bool { return len(fleet.Unread.GetUntracked()) > 0 })
	// The two answers come one right after the other.
	time.Sleep(500 * time.Millisecond)
	app.Settle()
	var cards []UsageCard
	app.Post(func() { cards = core.Untracked(s.Scope, fleet.Cards) })
	app.Settle()
	if len(cards) != 1 || cards[0].Sessions != 3 {
		t.Fatalf("the cards are %+v", cards)
	}
	if got := fleet.Unread.GetUntracked(); len(got) != 1 || got[0] != "Attic" {
		t.Errorf("left out are %q", got)
	}
}
