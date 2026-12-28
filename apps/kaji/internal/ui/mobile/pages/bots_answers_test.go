//go:build (darwin && !ios) || windows || (linux && !android)

package pages

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	orderui "github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone/orders"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// startBotPhone mounts page and the app's messages on a host with the bot luna, in the group docs.
func startBotPhone(t *testing.T, page func(*core.Scope, *state.AppState) core.Node) *phoneHostRig {
	t.Helper()
	return startPhoneHost(t, nil, func(h *phoneHost) {
		h.always(protocol.MsgBotListReq, map[string]any{"bots": []protocol.Bot{{ID: "luna", Name: "Luna", Provider: "codex"}}})
		h.always(protocol.MsgBotGroupListReq, map[string]any{"groups": []protocol.BotGroup{{ID: "docs", Name: "Docs", MemberBotIDs: []string{"luna"}}}})
		h.always(protocol.MsgBotMemoryGetReq, protocol.BotMemorySnapshot{BotID: "luna"})
	}, func(cx *core.Scope, s *state.AppState, _ *orderui.PhoneStudio) core.Node {
		return core.Group{page(cx, s), ui.Toasts{Toaster: s.Toasts}}
	})
}

func lunaPage(cx *core.Scope, s *state.AppState) core.Node { return PhoneBot(cx, s, "luna") }

// TestRefusedTopicOpensItsSheetAgain names a topic in a way that the host refuses.
func TestRefusedTopicOpensItsSheetAgain(t *testing.T) {
	const why, slug, content = "the name is not valid", "id:bot-topic-slug", "id:bot-topic-content"
	r := startBotPhone(t, lunaPage)
	r.host.answer(protocol.MsgBotMemoryTopicSetReq, func(json.RawMessage) (any, string) { return nil, why })
	r.s.Bots.SelectBot("luna")
	r.s.Bots.ActiveTab.Set(state.BotTabMemory)
	r.WaitFor("id:bot-topic-add", 5*time.Second)
	r.Press("id:bot-topic-add")
	r.Advance(time.Second)
	r.Type(slug, "旅行")
	r.Type(content, "Take the night train")
	r.Press("id:bot-topic-save-btn")
	r.WaitFor("text:"+why, 5*time.Second)
	r.Settle()
	for field, want := range map[string]string{slug: "旅行", content: "Take the night train"} {
		if !r.Exists(field) {
			t.Errorf("%s is gone", field)
		} else if got := r.Find(field).Text; got != want {
			t.Errorf("%s holds %q, want %q", field, got, want)
		}
	}
}

// TestUnreadMemorySaysWhyOnThePhone opens a bot and a group whose memory the host cannot read at first. Nothing can be written over the memory meanwhile, and the page says why.
func TestUnreadMemorySaysWhyOnThePhone(t *testing.T) {
	const why = "the disk is full"
	for _, c := range []struct {
		name, kind string
		page       func(*core.Scope, *state.AppState) core.Node
		open       func(*state.BotsState)
		saved      any
		editors    []string
	}{
		{"bot", protocol.MsgBotMemoryGetReq, lunaPage, func(b *state.BotsState) { b.SelectBot("luna"); b.ActiveTab.Set(state.BotTabMemory) },
			protocol.BotMemorySnapshot{BotID: "luna", Soul: "Be brief", Memory: "Be brief"}, []string{"id:bot-soul-editor", "id:bot-memory-editor"}},
		{"group", protocol.MsgBotGroupMemoryGetReq, func(cx *core.Scope, s *state.AppState) core.Node { return PhoneGroup(cx, s, "docs") }, func(b *state.BotsState) { b.SelectGroup("docs"); b.ActiveGroupTab.Set(state.BotGroupTabMemory) },
			protocol.BotGroupMemorySnapshot{GroupID: "docs", SharedMemory: "Be brief"}, []string{"id:bot-group-memory-editor"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := startBotPhone(t, c.page)
			r.host.answer(c.kind, func(json.RawMessage) (any, string) { return nil, why })
			c.open(r.s.Bots)
			r.WaitFor("text:"+why, 5*time.Second)
			r.Settle()
			for _, e := range c.editors {
				// The answer about the memory can come before the list of groups.
				r.WaitFor(e, 5*time.Second)
				if !r.Find(e).Input.Disabled {
					t.Errorf("%s takes text before the saved one is there", e)
				}
			}
			r.host.always(c.kind, c.saved)
			c.open(r.s.Bots)
			for _, e := range c.editors {
				r.WaitUntil(5*time.Second, func() bool { return r.Find(e).Text == "Be brief" })
				if r.Find(e).Input.Disabled {
					t.Errorf("%s stays closed", e)
				}
			}
		})
	}
}
