//go:build !js

package bots

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// helpDesk has bots whose turns end when the test lets them: what a bot answers is taken from answers by the word in its prompt.
type helpDesk struct {
	*groupFixture
	prompts chan string
	bots    []protocol.Bot
}

func newHelpDesk(t *testing.T, answer func(prompt string) string, names ...string) helpDesk {
	t.Helper()
	d := helpDesk{prompts: make(chan string, 64)}
	d.groupFixture = newGroupFixture(t, func(_ context.Context, prompt string) string {
		d.prompts <- prompt
		return answer(prompt)
	})
	_, d.bots = d.group(t, names...)
	return d
}

// blocked gives the bot a conversation with the owner and an item in it.
func (d helpDesk) blocked(t *testing.T, bot protocol.Bot) (string, protocol.BotItem) {
	t.Helper()
	chat, err := d.svc.Chat(t.Context(), protocol.BotChatRequest{BotID: bot.ID, Prompt: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	receive(t, d.prompts, "first turn")
	item, err := d.svc.UpsertItem(protocol.BotItem{BotID: bot.ID, Title: "Ship the page", Status: protocol.BotItemInProgress})
	if err != nil {
		t.Fatal(err)
	}
	return chat.Session.ID, item
}

func (d helpDesk) item(t *testing.T, id string) protocol.BotItem {
	t.Helper()
	it, ok, err := d.store.GetBotItem(id)
	if err != nil || !ok {
		t.Fatalf("item %s: %v %v", id, ok, err)
	}
	return it
}

func (d helpDesk) until(t *testing.T, id string, what string, ok func(protocol.BotItem) bool) protocol.BotItem {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		it := d.item(t, id)
		if ok(it) {
			return it
		}
		if time.Now().After(end) {
			t.Fatalf("the item is not %s: %+v", what, it)
		}
	}
}

// The answer of an asked bot wakes the one that is blocked, in the conversation it asked from.
func TestAnAnswerWakesTheBlockedBot(t *testing.T) {
	release := make(chan struct{})
	d := newHelpDesk(t, func(p string) string {
		if strings.Contains(p, "which port") {
			<-release
			return "Use port 8080"
		}
		return "ok"
	}, "Ann", "Ben")
	ann, ben := d.bots[0], d.bots[1]
	home, item := d.blocked(t, ann)
	if _, _, err := d.svc.AskForHelp(t.Context(), ann.ID, home, item.ID, ben.Handle, "which port?"); err != nil {
		t.Fatal(err)
	}
	if p := receive(t, d.prompts, "the question"); !strings.Contains(p, "which port?") {
		t.Fatalf("Ben was asked %q", p)
	}
	if it := d.item(t, item.ID); it.Status != protocol.BotItemWaiting || !it.HelpOpen() {
		t.Fatalf("the blocked item = %+v", it)
	}
	list, err := d.svc.ListBots()
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range list {
		if want := map[string]string{ann.ID: ben.ID}[b.ID]; b.WaitingOn != want {
			t.Errorf("%s waits on %q, want %q", b.Name, b.WaitingOn, want)
		}
	}
	if _, _, err := d.svc.AskForHelp(t.Context(), ann.ID, home, item.ID, ben.ID, "again?"); err == nil {
		t.Error("an item that waits was asked about again")
	}
	close(release)
	if p := receive(t, d.prompts, "the answer"); !strings.Contains(p, "Use port 8080") || !strings.Contains(p, item.ID) {
		t.Fatalf("Ann was woken with %q", p)
	}
	it := d.until(t, item.ID, "in progress", func(it protocol.BotItem) bool { return it.Status == protocol.BotItemInProgress })
	if it.HelpOpen() || !strings.Contains(it.Comments[len(it.Comments)-1].Body, "Use port 8080") {
		t.Errorf("the item after the answer = %+v", it)
	}
	if b, err := d.svc.GetBot(ann.ID); err != nil || b.WaitingOn != "" {
		t.Errorf("Ann still waits on %q, %v", b.WaitingOn, err)
	}
}

// A bot that asks a further one has not answered yet, and a row of waiting bots has an end.
func TestHelpGoesThroughSeveralBots(t *testing.T) {
	hold, last := make(chan struct{}), make(chan struct{})
	d := newHelpDesk(t, func(p string) string {
		switch {
		case strings.Contains(p, "ask-ben"):
			<-hold
			return "I asked Cid"
		case strings.Contains(p, "ask-cid"):
			<-last
			return "cid-knows"
		case strings.Contains(p, "cid-knows"):
			return "ben-passes-it-on"
		}
		return "ok"
	}, "Ann", "Ben", "Cid")
	ann, ben, cid := d.bots[0], d.bots[1], d.bots[2]
	home, item := d.blocked(t, ann)
	first, _, err := d.svc.AskForHelp(t.Context(), ann.ID, home, item.ID, ben.ID, "ask-ben")
	if err != nil {
		t.Fatal(err)
	}
	receive(t, d.prompts, "Ben's question")
	bens, err := d.svc.UpsertItem(protocol.BotItem{BotID: ben.ID, Title: "Help Ann", Status: protocol.BotItemInProgress})
	if err != nil {
		t.Fatal(err)
	}
	_, asked, err := d.svc.AskForHelp(t.Context(), ben.ID, first.Session.ID, bens.ID, cid.ID, "ask-cid")
	if err != nil {
		t.Fatal(err)
	}
	if asked.Help.Depth != 2 {
		t.Errorf("the second question has the depth %d", asked.Help.Depth)
	}
	receive(t, d.prompts, "Cid's question")
	close(hold)
	d.until(t, item.ID, "still waiting", func(protocol.BotItem) bool {
		a, _ := d.sessions.Get(first.Session.ID)
		return !workerBusy(a)
	})
	time.Sleep(50 * time.Millisecond)
	if it := d.item(t, item.ID); !it.HelpOpen() {
		t.Fatal("Ben's turn that only asked Cid was taken for his answer")
	}
	close(last)
	it := d.until(t, item.ID, "answered", func(it protocol.BotItem) bool { return !it.HelpOpen() })
	if body := it.Comments[len(it.Comments)-1].Body; !strings.Contains(body, "ben-passes-it-on") {
		t.Errorf("Ann was told %q", body)
	}
}

func TestHelpHasLimits(t *testing.T) {
	d := newHelpDesk(t, func(string) string { return "ok" }, "Ann", "Ben")
	ann, ben := d.bots[0], d.bots[1]
	home, item := d.blocked(t, ann)
	ask := func(from string) error {
		_, _, err := d.svc.AskForHelp(t.Context(), ann.ID, from, item.ID, ben.ID, "well?")
		return err
	}
	for i := range maxHelpTimes {
		if err := ask(home); err != nil {
			t.Fatalf("question %d: %v", i+1, err)
		}
		d.until(t, item.ID, "answered", func(it protocol.BotItem) bool { return !it.HelpOpen() })
	}
	if err := ask(home); err == nil || !strings.Contains(err.Error(), "bot_ask_owner") {
		t.Errorf("one question too many: %v", err)
	}
	other, err := d.svc.UpsertItem(protocol.BotItem{BotID: ben.ID, Title: "Another", Status: protocol.BotItemWaiting,
		Help: &protocol.BotItemHelp{BotID: ann.ID, SessionID: "se-asked", AskedFrom: "se-gone", Times: 1, Depth: maxHelpDepth, Open: true}})
	if err != nil {
		t.Fatal(err)
	}
	fresh, err := d.svc.UpsertItem(protocol.BotItem{BotID: ann.ID, Title: "Fresh", Status: protocol.BotItemInProgress})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := d.svc.AskForHelp(t.Context(), ann.ID, "se-asked", fresh.ID, ben.ID, "well?"); err == nil || !strings.Contains(err.Error(), "wait for each other") {
		t.Errorf("a row of bots that wait for each other has no end: %v", err)
	}
	if err := d.svc.DeleteItem(other.ID); err != nil {
		t.Fatal(err)
	}
	// Another bot's item is not the caller's to ask about.
	if _, _, err := d.svc.AskForHelp(t.Context(), ben.ID, home, fresh.ID, ann.ID, "well?"); err == nil {
		t.Error("a bot asked about the item of another one")
	}
}

// Nobody is left to take the answer, so the owner gets the item with the answer in it.
func TestAnAnswerNobodyWaitsForGoesToTheOwner(t *testing.T) {
	release := make(chan struct{})
	d := newHelpDesk(t, func(p string) string {
		if strings.Contains(p, "which port") {
			<-release
			return "Use port 8080"
		}
		return "ok"
	}, "Ann", "Ben")
	home, item := d.blocked(t, d.bots[0])
	if _, _, err := d.svc.AskForHelp(t.Context(), d.bots[0].ID, home, item.ID, d.bots[1].ID, "which port?"); err != nil {
		t.Fatal(err)
	}
	receive(t, d.prompts, "the question")
	if err := d.sessions.Delete(home); err != nil {
		t.Fatal(err)
	}
	close(release)
	it := d.until(t, item.ID, "before the owner", func(it protocol.BotItem) bool { return it.Status == protocol.BotItemNeedsYou })
	if !strings.Contains(it.Comments[len(it.Comments)-1].Body, "Use port 8080") {
		t.Errorf("the answer is lost: %+v", it.Comments)
	}
}

// A worker that asked another bot has not finished its item, and goes on with the answer.
func TestAWorkerWaitsForHelp(t *testing.T) {
	work, release := make(chan struct{}), make(chan struct{})
	d := newHelpDesk(t, func(p string) string {
		switch {
		case strings.Contains(p, "Use port 8080"):
			return "fixed"
		case strings.Contains(p, "which port"):
			<-release
			return "Use port 8080"
		case strings.Contains(p, "fix-the-link"):
			<-work
		}
		return "ok"
	}, "Ann", "Ben")
	ann, ben := d.bots[0], d.bots[1]
	w, err := d.svc.SpawnWorker(t.Context(), protocol.BotWorkerSpawnRequest{BotID: ann.ID, Prompt: "fix-the-link"})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := d.svc.AskForHelp(t.Context(), ann.ID, w.Session.ID, w.Item.ID, ben.ID, "which port?"); err != nil {
		t.Fatal(err)
	}
	close(work)
	d.until(t, w.Item.ID, "idle", func(protocol.BotItem) bool {
		a, _ := d.sessions.Get(w.Session.ID)
		return !workerBusy(a)
	})
	if it := d.item(t, w.Item.ID); it.SessionID != w.Session.ID || !it.HelpOpen() {
		t.Fatalf("the worker lost its item while it waits: %+v", it)
	}
	close(release)
	it := d.until(t, w.Item.ID, "ready for review", func(it protocol.BotItem) bool { return it.Status == protocol.BotItemNeedsYou })
	if !strings.Contains(it.Comments[len(it.Comments)-1].Body, "fixed") {
		t.Errorf("the worker's result is missing: %+v", it.Comments)
	}
}

// An answer that came while the daemon was down is taken back at the next start.
func TestAnAnswerSurvivesARestart(t *testing.T) {
	d := newHelpDesk(t, func(p string) string {
		if strings.Contains(p, "which port") {
			return "Use port 8080"
		}
		return "ok"
	}, "Ann", "Ben")
	ann, ben := d.bots[0], d.bots[1]
	home, item := d.blocked(t, ann)
	res, _, err := d.svc.MessageBot(t.Context(), ann.ID, home, ben.ID, "which port?", true, false)
	if err != nil {
		t.Fatal(err)
	}
	receive(t, d.prompts, "the question")
	d.until(t, item.ID, "idle", func(protocol.BotItem) bool {
		a, _ := d.sessions.Get(res.Session.ID)
		return !workerBusy(a)
	})
	time.Sleep(50 * time.Millisecond)
	item.Status, item.Help = protocol.BotItemWaiting, &protocol.BotItemHelp{BotID: ben.ID, SessionID: res.Session.ID, AskedFrom: home, Times: 1, Depth: 1, Open: true}
	if _, err := d.store.SaveBotItem(item); err != nil {
		t.Fatal(err)
	}
	d.svc.recoverHelp()
	if p := receive(t, d.prompts, "the answer"); !strings.Contains(p, "Use port 8080") {
		t.Fatalf("Ann was woken with %q", p)
	}
}

// restarted is a daemon that closed while its bots worked, as the next one finds it. The agents of the first one answer nothing any more.
func restarted(t *testing.T, before helpDesk, home string, answer func(prompt string) string) helpDesk {
	t.Helper()
	before.sessions.HoldTurnsForClose()
	if n := before.sessions.CaptureRunningForRestart(); n != 1 {
		t.Fatalf("%d sessions were at work, want 1", n)
	}
	d := helpDesk{prompts: make(chan string, 64), bots: before.bots}
	d.groupFixture = newGroupFixtureAt(t, home, func(_ context.Context, prompt string) string {
		d.prompts <- prompt
		return answer(prompt)
	})
	return d
}

func deskThatRestarts(t *testing.T, word string) (d helpDesk, home string) {
	t.Helper()
	never := make(chan struct{})
	home = t.TempDir()
	d = helpDesk{prompts: make(chan string, 64)}
	d.groupFixture = newGroupFixtureAt(t, home, func(_ context.Context, p string) string {
		d.prompts <- p
		if strings.Contains(p, word) {
			<-never
		}
		return "ok"
	})
	t.Cleanup(func() { close(never) })
	_, d.bots = d.group(t, "Ann", "Ben")
	return d, home
}

// A restart cuts the turn of the asked bot, which goes on with it in the next daemon. Its answer is what comes then, and not that there was none.
func TestABotThatGoesOnAfterARestartAnswers(t *testing.T) {
	before, home := deskThatRestarts(t, "which port")
	ann, ben := before.bots[0], before.bots[1]
	asking, item := before.blocked(t, ann)
	if _, _, err := before.svc.AskForHelp(t.Context(), ann.ID, asking, item.ID, ben.ID, "which port?"); err != nil {
		t.Fatal(err)
	}
	receive(t, before.prompts, "the question")
	d := restarted(t, before, home, func(p string) string {
		if strings.Contains(p, "is blocked on its item") {
			return "Use port 8080"
		}
		return "ok"
	})
	d.svc.recoverHelp()
	if it := d.item(t, item.ID); !it.HelpOpen() || it.Status != protocol.BotItemWaiting {
		t.Fatalf("the question ended although Ben goes on with it: %+v", it)
	}
	d.sessions.ResumeRecoveredSessions("")
	it := d.until(t, item.ID, "in progress", func(it protocol.BotItem) bool { return it.Status == protocol.BotItemInProgress })
	if body := it.Comments[len(it.Comments)-1].Body; !strings.Contains(body, "Use port 8080") {
		t.Errorf("the answer is %q", body)
	}
}

// A worker whose turn a restart cut is not finished either.
func TestAWorkerThatGoesOnAfterARestartKeepsItsItem(t *testing.T) {
	before, home := deskThatRestarts(t, "fix-the-link")
	w, err := before.svc.SpawnWorker(t.Context(), protocol.BotWorkerSpawnRequest{BotID: before.bots[0].ID, Prompt: "fix-the-link"})
	if err != nil {
		t.Fatal(err)
	}
	receive(t, before.prompts, "the work")
	d := restarted(t, before, home, func(string) string { return "fixed" })
	d.svc.recoverWorkers()
	if it := d.item(t, w.Item.ID); it.SessionID != w.Session.ID || it.Status != protocol.BotItemInProgress {
		t.Fatalf("the worker lost its item: %+v", it)
	}
	d.sessions.ResumeRecoveredSessions("")
	it := d.until(t, w.Item.ID, "ready for review", func(it protocol.BotItem) bool { return it.Status == protocol.BotItemNeedsYou })
	if body := it.Comments[len(it.Comments)-1].Body; !strings.Contains(body, "fixed") {
		t.Errorf("the result is %q", body)
	}
}
