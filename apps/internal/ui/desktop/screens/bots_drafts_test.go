//go:build !js

package screens

import (
	"encoding/json"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fakehost"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// startBotPages mounts the bots screen on a host with two bots and two groups. The first group's shared memory is what notes holds, and the second has none.
func startBotPages(t *testing.T, opts ...nsgotest.Option) (r *fakehost.App, notes *atomic.Value) {
	t.Helper()
	notes = &atomic.Value{}
	notes.Store("Ship on Fridays")
	r = fakehost.Start(t, func(h *fakehost.Host) {
		h.Always(protocol.MsgBotListReq, map[string]any{"bots": []protocol.Bot{{ID: "luna", Name: "Luna", Handle: "luna", Provider: "codex"}, {ID: "otto", Name: "Otto", Handle: "otto", Provider: "codex"}}})
		h.Always(protocol.MsgBotGroupListReq, map[string]any{"groups": []protocol.BotGroup{{ID: "docs", Name: "Docs", MemberBotIDs: []string{"luna"}}, {ID: "ops", Name: "Ops", MemberBotIDs: []string{"otto"}}}})
		h.Answer(protocol.MsgBotGroupMemoryGetReq, func(raw json.RawMessage) (any, string) {
			var req struct {
				GroupID string `json:"groupId"`
			}
			if err := json.Unmarshal(raw, &req); err != nil {
				return nil, err.Error()
			}
			snap := protocol.BotGroupMemorySnapshot{GroupID: req.GroupID}
			if req.GroupID == "docs" {
				snap.SharedMemory = notes.Load().(string)
			}
			return snap, ""
		})
		h.Answer(protocol.MsgBotMemoryGetReq, func(raw json.RawMessage) (any, string) {
			var req struct {
				BotID string `json:"botId"`
			}
			if err := json.Unmarshal(raw, &req); err != nil {
				return nil, err.Error()
			}
			return protocol.BotMemorySnapshot{BotID: req.BotID, Soul: "I am " + req.BotID}, ""
		})
	}, BotsScreen, opts...)
	r.WaitUntil(5*time.Second, func() bool {
		return len(r.State.Bots.Bots.GetUntracked()) == 2 && len(r.State.Bots.Groups.GetUntracked()) == 2
	})
	return r, notes
}

func openGroup(t *testing.T, r *fakehost.App, id string, tab state.BotGroupTab) {
	t.Helper()
	r.State.Bots.SelectGroup(id)
	r.State.Bots.ActiveGroupTab.Set(tab)
	r.WaitUntil(5*time.Second, func() bool {
		snap := r.State.Bots.GroupMemory.GetUntracked()
		return snap != nil && snap.GroupID == id
	})
	r.Settle()
}

// TestQuickGroupChangesAddUp changes a group again before the host has answered the change before, which carries the whole group.
func TestQuickGroupChangesAddUp(t *testing.T) {
	answer := make(chan struct{})
	r, _ := startBotPages(t)
	r.Host.Answer(protocol.MsgBotGroupUpsertReq, func(raw json.RawMessage) (any, string) {
		<-answer
		var g protocol.BotGroup
		if err := json.Unmarshal(raw, &g); err != nil {
			return nil, err.Error()
		}
		return g, ""
	})
	openGroup(t, r, "docs", state.BotGroupTabSettings)
	r.WaitFor("id:bot-group-toggle-member-otto", 3*time.Second)
	r.Press("id:bot-group-toggle-member-otto")
	r.Press("id:bot-group-readonly-switch")
	r.Settle()
	close(answer)
	r.WaitUntil(5*time.Second, func() bool { return len(r.Host.Got(protocol.MsgBotGroupUpsertReq)) == 2 })
	docs := func() protocol.BotGroup {
		groups := r.State.Bots.Groups.GetUntracked()
		return groups[slices.IndexFunc(groups, func(g protocol.BotGroup) bool { return g.ID == "docs" })]
	}
	r.WaitUntil(5*time.Second, func() bool { return docs().ReadOnly })
	r.Settle()
	if g := docs(); len(g.MemberBotIDs) != 2 || !g.ReadOnly {
		t.Errorf("the group has the members %q, read-only %v", g.MemberBotIDs, g.ReadOnly)
	}
}

// TestGroupMemoryStaysWithItsGroup opens a group without shared memory after one that has some.
func TestGroupMemoryStaysWithItsGroup(t *testing.T) {
	r, notes := startBotPages(t)
	const editor = "id:bot-group-memory-editor"
	openGroup(t, r, "docs", state.BotGroupTabMemory)
	r.WaitUntil(5*time.Second, func() bool { return r.Find(editor).Text == "Ship on Fridays" })
	openGroup(t, r, "ops", state.BotGroupTabMemory)
	if got := r.Find(editor).Text; got != "" {
		t.Errorf("a group without shared memory shows %q", got)
	}

	// A bot of the group writes to the memory while it is being edited.
	openGroup(t, r, "docs", state.BotGroupTabMemory)
	r.Clear(editor)
	r.Type(editor, "Ship on Mondays")
	notes.Store("Ship on Fridays\nAsk Otto first")
	r.State.Bots.LoadGroupDetails("docs")
	r.WaitUntil(5*time.Second, func() bool {
		return r.State.Bots.GroupMemory.GetUntracked().SharedMemory == notes.Load().(string)
	})
	r.Settle()
	if got := r.Find(editor).Text; got != "Ship on Mondays" {
		t.Errorf("a reload turned the edit into %q", got)
	}
}

// TestDraftsStayWithTheirBotAndGroup types to one bot and one group, and opens another of each before sending.
func TestDraftsStayWithTheirBotAndGroup(t *testing.T) {
	r, _ := startBotPages(t)
	const group, bot, slug = "id:bot-group-composer", "id:bot-chat-input", "id:bot-topic-slug"
	expect := func(where, field, want string) {
		t.Helper()
		r.WaitFor(field, 5*time.Second)
		if got := r.Find(field).Text; got != want {
			t.Errorf("%s: the field reads %q, want %q", where, got, want)
		}
	}
	openGroup(t, r, "docs", state.BotGroupTabChat)
	r.Type(group, "Publish the page")
	openGroup(t, r, "ops", state.BotGroupTabChat)
	expect("the other group", group, "")
	openGroup(t, r, "docs", state.BotGroupTabChat)
	expect("the group again", group, "Publish the page")

	openBot := func(id string, tab state.BotTab) {
		t.Helper()
		r.State.Bots.SelectBot(id)
		r.State.Bots.ActiveTab.Set(tab)
		r.WaitUntil(5*time.Second, func() bool {
			snap := r.State.Bots.Memory.GetUntracked()
			return snap != nil && snap.BotID == id
		})
		r.Settle()
	}
	openBot("luna", state.BotTabHome)
	r.WaitFor(bot, 5*time.Second)
	r.Type(bot, "Read my mail")
	openBot("otto", state.BotTabHome)
	expect("the other bot", bot, "")
	openBot("luna", state.BotTabHome)
	expect("the bot again", bot, "Read my mail")

	openBot("luna", state.BotTabMemory)
	r.WaitFor(slug, 5*time.Second)
	r.Type(slug, "travel")
	openBot("otto", state.BotTabMemory)
	expect("the other bot's topics", slug, "")
}

// TestUnsentTextsOutliveTheApp writes a message to a bot, one to a group and a task for a worker, and closes the app before sending.
func TestUnsentTextsOutliveTheApp(t *testing.T) {
	const chat, group, toggle, worker = "id:bot-chat-input", "id:bot-group-composer", "id:bot-worker-toggle-btn", "id:bot-worker-prompt"
	home := func(r *fakehost.App, id string) {
		r.State.Bots.SelectBot(id)
		r.State.Bots.ActiveTab.Set(state.BotTabHome)
		r.WaitFor(chat, 5*time.Second)
		r.Press(toggle)
		r.WaitFor(worker, 5*time.Second)
	}
	r, _ := startBotPages(t)
	home(r, "luna")
	r.Type(chat, "Read my mail")
	r.Type(worker, "Sort the photos")
	openGroup(t, r, "docs", state.BotGroupTabChat)
	r.Type(group, "Publish the page")
	kept := ""
	r.WaitUntil(5*time.Second, func() bool {
		kept, _ = r.Storage().GetItem("kaji.composerDrafts")
		return strings.Contains(kept, "Publish the page") && strings.Contains(kept, "Sort the photos") && strings.Contains(kept, "Read my mail")
	})

	r, _ = startBotPages(t, nsgotest.Storage(map[string]string{"kaji.composerDrafts": kept}))
	for id, want := range map[string][2]string{"luna": {"Read my mail", "Sort the photos"}, "otto": {}} {
		home(r, id)
		if got := [2]string{r.Find(chat).Text, r.Find(worker).Text}; got != want {
			t.Errorf("%s's page reads %q, want %q", id, got, want)
		}
	}
	openGroup(t, r, "docs", state.BotGroupTabChat)
	if got := r.Find(group).Text; got != "Publish the page" {
		t.Errorf("the group's page reads %q", got)
	}
}

// TestRefusedMessageGoesBackToItsPage has the host refuse a message while the page of another bot or group is open, whose empty field must not take it when its own page opens.
func TestRefusedMessageGoesBackToItsPage(t *testing.T) {
	r, _ := startBotPages(t)
	refuse := func(kind, why string) {
		r.Host.Answer(kind, func(json.RawMessage) (any, string) { return nil, why })
	}
	refuse(protocol.MsgBotChatReq, "the disk is full")
	refuse(protocol.MsgBotGroupSendReq, "the group is paused")
	openBot := func(id string) {
		r.State.Bots.SelectBot(id)
		r.State.Bots.ActiveTab.Set(state.BotTabHome)
		r.Settle()
	}
	showGroup := func(id string) { openGroup(t, r, id, state.BotGroupTabChat) }
	for _, c := range []struct {
		name, field, why, from, other string
		open                          func(id string)
		send                          func()
	}{
		{"bot", "id:bot-chat-input", "the disk is full", "luna", "otto", openBot, func() { r.State.Bots.ChatWithOptions("luna", "Read my mail", false) }},
		{"group", "id:bot-group-composer", "the group is paused", "docs", "ops", showGroup, func() { r.State.Bots.SendGroupMessage("docs", "Read my mail", "") }},
	} {
		// No subtest: the pages belong to this goroutine.
		expect := func(where, want string) {
			t.Helper()
			r.WaitFor(c.field, 5*time.Second)
			r.Settle()
			if got := r.Find(c.field).Text; got != want {
				t.Errorf("%s, %s: the field reads %q, want %q", c.name, where, got, want)
			}
		}
		c.open(c.other)
		c.send()
		r.WaitFor("text:"+c.why, 5*time.Second)
		expect("the page open meanwhile", "")
		c.open(c.from)
		expect("its own page", "Read my mail")
		c.open(c.other)
		expect("the other page afterwards", "")
	}
}

// TestNothingIsSentFromAnEmptyField turns a button off while its field is empty, so that none looks as if it worked.
func TestNothingIsSentFromAnEmptyField(t *testing.T) {
	r, _ := startBotPages(t)
	check := func(field, button string) {
		t.Helper()
		for _, text := range []string{"", "notes"} {
			r.Type("id:"+field, text)
			r.Settle()
			if got := r.Find("id:" + button).Props.Disabled; got != (text == "") {
				t.Errorf("%s with %q in its field is off: %v", button, text, got)
			}
		}
	}
	openGroup(t, r, "docs", state.BotGroupTabChat)
	check("bot-group-composer", "bot-group-send-btn")
	r.State.Bots.SelectBot("luna")
	r.State.Bots.ActiveTab.Set(state.BotTabHome)
	r.WaitFor("id:bot-chat-input", 3*time.Second)
	check("bot-chat-input", "bot-chat-send-btn")
	r.State.Bots.ActiveTab.Set(state.BotTabItems)
	r.WaitFor("id:bot-item-new-title", 3*time.Second)
	check("bot-item-new-title", "bot-item-create-btn")
}
