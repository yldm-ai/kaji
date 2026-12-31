//go:build !js

package screens

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fakehost"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestMemoryStaysWithItsBot tidies up one bot's memory and opens another bot before the host is done.
func TestMemoryStaysWithItsBot(t *testing.T) {
	r, _ := startBotPages(t)
	const soul, save = "id:bot-soul-editor", "id:bot-soul-save-btn"
	tidied := make(chan struct{})
	r.Host.Answer(protocol.MsgBotMemoryUpkeepReq, func(json.RawMessage) (any, string) {
		<-tidied
		return protocol.BotMemoryUpkeepResult{BotID: "luna", Changed: true, Snapshot: protocol.BotMemorySnapshot{BotID: "luna", Soul: "I am luna", Memory: "Tidy"}}, ""
	})
	r.State.Bots.SelectBot("luna")
	r.State.Bots.ActiveTab.Set(state.BotTabMemory)
	r.WaitUntil(5*time.Second, func() bool { return r.Exists(soul) && r.Find(soul).Text == "I am luna" })
	r.Press("id:bot-memory-upkeep-btn")
	r.WaitUntil(5*time.Second, func() bool { return len(r.Host.Got(protocol.MsgBotMemoryUpkeepReq)) == 1 })

	read := make(chan struct{})
	r.Host.Answer(protocol.MsgBotMemoryGetReq, func(json.RawMessage) (any, string) {
		<-read
		return protocol.BotMemorySnapshot{BotID: "otto", Soul: "I am otto"}, ""
	})
	r.State.Bots.SelectBot("otto")
	r.Settle()
	if got := r.Find(soul).Text; got != "" {
		t.Errorf("a bot whose soul has not been read shows %q", got)
	}
	if !r.Find(soul).Input.Disabled || !r.Find(save).Props.Disabled {
		t.Error("a soul that has not been read can be replaced")
	}
	close(read)
	r.WaitUntil(5*time.Second, func() bool { return r.Find(soul).Text == "I am otto" })

	close(tidied)
	r.WaitUntil(5*time.Second, func() bool { return !r.State.Bots.UpkeepBusy.GetUntracked() })
	r.Settle()
	if got := r.Find(soul).Text; got != "I am otto" {
		t.Errorf("the late answer about luna left otto with %q", got)
	}
	if got := r.Find("id:bot-memory-editor").Text; got != "" {
		t.Errorf("otto is about to remember luna's %q", got)
	}
}

// TestRefusedBotTextsComeBack names a topic, a skill and a person in a way that the host refuses.
func TestRefusedBotTextsComeBack(t *testing.T) {
	const why = "the name is not valid"
	forms := []struct {
		kind, submit string
		tab          state.BotTab
		fields       []string
	}{
		{protocol.MsgBotMemoryTopicSetReq, "id:bot-topic-save-btn", state.BotTabMemory, []string{"id:bot-topic-slug", "id:bot-topic-content"}},
		{protocol.MsgBotSkillSetReq, "id:bot-skill-save-btn", state.BotTabMemory, []string{"id:bot-skill-slug", "id:bot-skill-content"}},
		{protocol.MsgBotAccessAddReq, "id:bot-access-add-btn", state.BotTabAccess, []string{"id:bot-access-principal", "id:bot-access-name"}},
		{protocol.MsgBotItemUpsertReq, "id:bot-item-create-btn", state.BotTabItems, []string{"id:bot-item-new-title"}},
		{protocol.MsgBotConnectorUpsertReq, "id:bot-connector-add-btn", state.BotTabAccess, []string{"id:bot-connector-target"}},
	}
	for _, c := range forms {
		t.Run(c.submit, func(t *testing.T) {
			r, _ := startBotPages(t)
			r.State.Bots.SelectBot("luna")
			r.State.Bots.ActiveTab.Set(c.tab)
			r.WaitFor(c.submit, 5*time.Second)
			r.Host.Answer(c.kind, func(json.RawMessage) (any, string) { return nil, why })
			for i, f := range c.fields {
				r.Type(f, []string{"旅行", "Take the night train"}[i])
			}
			r.Press(c.submit)
			r.WaitUntil(5*time.Second, func() bool { return len(r.Host.Got(c.kind)) == 1 })
			r.WaitFor("text:"+why, 5*time.Second)
			r.Settle()
			for i, f := range c.fields {
				if got, want := r.Find(f).Text, []string{"旅行", "Take the night train"}[i]; got != want {
					t.Errorf("%s holds %q, want %q", f, got, want)
				}
			}
		})
	}
}

// TestRefusedTextsStayWithTheirBotAndGroup opens another bot or group before the host refuses what was sent for the first one.
func TestRefusedTextsStayWithTheirBotAndGroup(t *testing.T) {
	const why = "nobody has that name"
	// after presses submit, opens the next page while the host still thinks, and waits for the refusal.
	after := func(t *testing.T, r *fakehost.App, kind, submit string, next func()) {
		t.Helper()
		answer := make(chan struct{})
		r.Host.Answer(kind, func(json.RawMessage) (any, string) {
			<-answer
			return nil, why
		})
		r.Press(submit)
		r.WaitUntil(5*time.Second, func() bool { return len(r.Host.Got(kind)) == 1 })
		next()
		r.Settle()
		close(answer)
		r.WaitFor("text:"+why, 5*time.Second)
		r.Settle()
	}
	empty := func(t *testing.T, r *fakehost.App, fields ...string) {
		t.Helper()
		for _, f := range fields {
			r.WaitFor(f, 5*time.Second)
			if got := r.Find(f).Text; got != "" {
				t.Errorf("%s holds %q, which was meant for another", f, got)
			}
		}
	}
	bot := func(t *testing.T, tab state.BotTab) *fakehost.App {
		t.Helper()
		r, _ := startBotPages(t)
		r.State.Bots.SelectBot("luna")
		r.State.Bots.ActiveTab.Set(tab)
		return r
	}
	t.Run("access rule", func(t *testing.T) {
		const principal, name = "id:bot-access-principal", "id:bot-access-name"
		r := bot(t, state.BotTabAccess)
		r.WaitFor(principal, 5*time.Second)
		r.Type(principal, "U123")
		r.Type(name, "Mika")
		after(t, r, protocol.MsgBotAccessAddReq, "id:bot-access-add-btn", func() { r.State.Bots.SelectBot("otto") })
		empty(t, r, principal, name)
		r.Press("id:bot-access-add-btn")
		r.Settle()
		if got := r.Host.Got(protocol.MsgBotAccessAddReq); len(got) != 1 {
			t.Errorf("one more press gave otto a rule meant for luna: %s", got[1:])
		}
	})
	t.Run("access rule not sent", func(t *testing.T) {
		const principal = "id:bot-access-principal"
		r := bot(t, state.BotTabAccess)
		r.WaitFor(principal, 5*time.Second)
		r.Type(principal, "U123")
		r.State.Bots.SelectBot("otto")
		r.Settle()
		empty(t, r, principal)
	})
	t.Run("worker", func(t *testing.T) {
		const toggle, prompt = "id:bot-worker-toggle-btn", "id:bot-worker-prompt"
		r := bot(t, state.BotTabHome)
		r.WaitFor(toggle, 5*time.Second)
		r.Press(toggle)
		r.WaitFor(prompt, 5*time.Second)
		r.Type(prompt, "Sort the photos")
		after(t, r, protocol.MsgBotWorkerSpawnReq, "id:bot-worker-spawn-btn", func() { r.State.Bots.SelectBot("otto") })
		if r.Exists(prompt) {
			t.Errorf("otto's page opened the form with %q", r.Find(prompt).Text)
		}
	})
	t.Run("group file", func(t *testing.T) {
		const name, body = "id:bot-group-file-name", "id:bot-group-file-content"
		r, _ := startBotPages(t)
		openGroup(t, r, "docs", state.BotGroupTabMemory)
		r.WaitFor(name, 5*time.Second)
		r.Type(name, "plan.md")
		r.Type(body, "Ship it")
		after(t, r, protocol.MsgBotGroupFileWriteReq, "id:bot-group-file-save", func() { openGroup(t, r, "ops", state.BotGroupTabMemory) })
		empty(t, r, name, body)
	})
}

// TestUnreadMemorySaysWhy opens a bot and a group whose memory the host cannot read at first. Nothing can be written over the memory meanwhile, and the page says why.
func TestUnreadMemorySaysWhy(t *testing.T) {
	const why = "the disk is full"
	bot := func(b *state.BotsState) { b.SelectBot("luna"); b.ActiveTab.Set(state.BotTabMemory) }
	group := func(b *state.BotsState) { b.SelectGroup("docs"); b.ActiveGroupTab.Set(state.BotGroupTabMemory) }
	for _, c := range []struct {
		name, kind string
		open       func(*state.BotsState)
		saved      any
		editors    []string
	}{
		{"bot", protocol.MsgBotMemoryGetReq, bot, protocol.BotMemorySnapshot{BotID: "luna", Soul: "Be brief", Memory: "Be brief"}, []string{"id:bot-soul-editor", "id:bot-memory-editor"}},
		{"group", protocol.MsgBotGroupMemoryGetReq, group, protocol.BotGroupMemorySnapshot{GroupID: "docs", SharedMemory: "Be brief"}, []string{"id:bot-group-memory-editor"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r, _ := startBotPages(t)
			r.Host.Answer(c.kind, func(json.RawMessage) (any, string) { return nil, why })
			c.open(r.State.Bots)
			r.WaitFor("text:"+why, 5*time.Second)
			r.Settle()
			for _, e := range c.editors {
				if !r.Find(e).Input.Disabled {
					t.Errorf("%s takes text before the saved one is there", e)
				}
			}
			r.Host.Always(c.kind, c.saved)
			c.open(r.State.Bots)
			for _, e := range c.editors {
				r.WaitUntil(5*time.Second, func() bool { return r.Find(e).Text == "Be brief" })
				if r.Find(e).Input.Disabled {
					t.Errorf("%s stays closed", e)
				}
			}
		})
	}
}

// TestMemoryTextsWaitWhileAnotherTabShows writes in every field of a bot's memory, looks at its access rules and comes back.
func TestMemoryTextsWaitWhileAnotherTabShows(t *testing.T) {
	r, _ := startBotPages(t)
	r.State.Bots.SelectBot("luna")
	r.State.Bots.ActiveTab.Set(state.BotTabMemory)
	const soul = "id:bot-soul-editor"
	r.WaitUntil(5*time.Second, func() bool { return r.Exists(soul) && r.Find(soul).Text == "I am luna" })
	written := map[string]string{soul: "I am luna, and brief", "id:bot-memory-editor": "Ship on Fridays", "id:bot-topic-slug": "travel", "id:bot-topic-content": "Take the night train", "id:bot-skill-slug": "packing", "id:bot-skill-content": "Roll the shirts"}
	for id, text := range written {
		r.Type(id, text)
	}
	r.Settle()
	was := map[string]string{}
	for id := range written {
		was[id] = r.Find(id).Text
	}
	r.State.Bots.ActiveTab.Set(state.BotTabAccess)
	r.Settle()
	r.State.Bots.ActiveTab.Set(state.BotTabMemory)
	r.WaitFor(soul, 5*time.Second)
	r.Settle()
	for id, want := range was {
		if got := r.Find(id).Text; got != want || got == "" {
			t.Errorf("%s holds %q, want %q", id, got, want)
		}
	}
	r.State.Bots.SelectBot("otto")
	r.WaitUntil(5*time.Second, func() bool { return r.Exists(soul) && r.Find(soul).Text == "I am otto" })
	for id := range written {
		if got := r.Find(id).Text; id != soul && got != "" {
			t.Errorf("another bot's %s holds %q", id, got)
		}
	}
}

// TestBotFilesKeepTheirLines writes a topic, a skill and a file of a group, each of more than one line.
func TestBotFilesKeepTheirLines(t *testing.T) {
	const text = "Pack light\nTake the night train"
	for _, c := range []struct{ name, body, save, kind string }{
		{"id:bot-topic-slug", "id:bot-topic-content", "id:bot-topic-save-btn", protocol.MsgBotMemoryTopicSetReq},
		{"id:bot-skill-slug", "id:bot-skill-content", "id:bot-skill-save-btn", protocol.MsgBotSkillSetReq},
		{"id:bot-group-file-name", "id:bot-group-file-content", "id:bot-group-file-save", protocol.MsgBotGroupFileWriteReq},
	} {
		t.Run(c.kind, func(t *testing.T) {
			r, _ := startBotPages(t)
			if c.kind == protocol.MsgBotGroupFileWriteReq {
				openGroup(t, r, "docs", state.BotGroupTabMemory)
			} else {
				r.State.Bots.SelectBot("luna")
				r.State.Bots.ActiveTab.Set(state.BotTabMemory)
				r.WaitUntil(5*time.Second, func() bool { return r.State.Bots.Memory.GetUntracked() != nil && r.Exists(c.body) })
			}
			r.Type(c.name, "travel")
			r.Type(c.body, text)
			r.Press(c.save)
			r.WaitUntil(5*time.Second, func() bool { return len(r.Host.Got(c.kind)) > 0 })
			var sent struct{ Content string }
			if err := json.Unmarshal(r.Host.Got(c.kind)[0], &sent); err != nil || sent.Content != text {
				t.Errorf("the host was sent %q (%v)", sent.Content, err)
			}
		})
	}
}
