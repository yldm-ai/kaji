//go:build (darwin && !ios) || windows || (linux && !android)

package pages

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	orderui "github.com/yldm-ai/kaji/apps/internal/ui/phone/orders"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// startBotPhone mounts page and the app's messages on a host with the bot luna, in the group docs.
func startBotPhone(t *testing.T, page func(*core.Scope, *state.AppState) core.Node, opts ...nsgotest.Option) *phoneHostRig {
	t.Helper()
	return startPhoneHost(t, nil, func(h *phoneHost) {
		h.always(protocol.MsgBotListReq, map[string]any{"bots": []protocol.Bot{{ID: "luna", Name: "Luna", Provider: "codex"}}})
		h.always(protocol.MsgBotGroupListReq, map[string]any{"groups": []protocol.BotGroup{{ID: "docs", Name: "Docs", MemberBotIDs: []string{"luna"}}}})
		h.always(protocol.MsgBotMemoryGetReq, protocol.BotMemorySnapshot{BotID: "luna"})
	}, func(cx *core.Scope, s *state.AppState, _ *orderui.PhoneStudio) core.Node {
		return core.Group{page(cx, s), ui.Toasts{Toaster: s.Toasts}}
	}, opts...)
}

// TestBotTabsStayWholeOnANarrowPhone measures the names of a bot's tabs in the language where they are longest.
func TestBotTabsStayWholeOnANarrowPhone(t *testing.T) {
	tabs := func(width core.Points) map[state.BotTab]core.Points {
		r := startBotPhone(t, lunaPage, nsgotest.Size(width, 640), nsgotest.Environment(core.Environment{Locale: "ja", Idiom: core.IdiomPhone}))
		r.s.Bots.SelectBot("luna")
		out := map[state.BotTab]core.Points{}
		for _, tab := range []state.BotTab{state.BotTabMessages, state.BotTabActivity, state.BotTabItems, state.BotTabMemory, state.BotTabAccess} {
			name := locales.BotsTabMessages(r.s.Scope)
			switch tab {
			case state.BotTabActivity:
				name = locales.BotsTabActivity(r.s.Scope)
			case state.BotTabItems:
				name = locales.BotsTabItems(r.s.Scope)
			case state.BotTabMemory:
				name = locales.BotsTabMemoryShort(r.s.Scope)
			case state.BotTabAccess:
				name = locales.BotsTabAccessShort(r.s.Scope)
			}
			r.WaitFor("id:bot-tab-"+string(tab), 5*time.Second)
			out[tab] = r.Find("id:bot-tab-" + string(tab) + " >> text:" + name).Frame.Size.Width
		}
		return out
	}
	narrow, whole := tabs(320), tabs(700)
	for tab, got := range narrow {
		if got < whole[tab] {
			t.Errorf("%s has %v for its %v", tab, got, whole[tab])
		}
	}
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

// TestBotMessagesReadBackPastItsWork opens a bot whose newest pages hold nothing but work: the page reads back to the messages before it, and gives up on a history that has none.
func TestBotMessagesReadBackPastItsWork(t *testing.T) {
	const session, pageSize = "agent-a", 5
	for _, c := range []struct {
		name  string
		last  int64 // the newest row
		talks bool  // whether the oldest row is a message
		want  int   // older pages asked for
	}{
		{"a message after three pages of work", 20, true, 3},
		{"only work", 20, false, 3},
		{"only work without end", 5000, false, 20},
	} {
		t.Run(c.name, func(t *testing.T) {
			bot := protocol.Bot{ID: "luna", Name: "Luna", Provider: "codex", HomeSessionID: session}
			older := func(raw json.RawMessage) bool {
				var req protocol.FetchTimelineRequest
				return json.Unmarshal(raw, &req) == nil && req.Direction == protocol.TimelineDirectionBefore
			}
			r := startPhoneHost(t, []protocol.SessionSnapshot{controlTalk("a", 10)}, func(h *phoneHost) {
				h.always(protocol.MsgBotListReq, map[string]any{"bots": []protocol.Bot{bot}})
				h.always(protocol.MsgTimelineSetSubscriptionReq, protocol.SetTimelineSubscriptionResponse{SubscriptionID: "sub", SessionIDs: []string{session}})
				h.answer(protocol.MsgFetchTimelineReq, func(raw json.RawMessage) (any, string) {
					var req protocol.FetchTimelineRequest
					if err := json.Unmarshal(raw, &req); err != nil {
						return nil, err.Error()
					}
					end := c.last
					if older(raw) {
						end = req.Cursor.Seq - 1
					}
					var rows []protocol.TimelineRow
					for seq := max(1, end-pageSize+1); seq <= end; seq++ {
						it := protocol.TimelineItem{ID: fmt.Sprint("i", seq), Type: protocol.TimelineToolCall, ToolName: "Bash", ToolStatus: protocol.ToolCallCompleted}
						if seq == 1 && c.talks {
							it = protocol.TimelineItem{ID: "i1", Type: protocol.TimelineUserMessage, Text: "Tidy up the house"}
						}
						rows = append(rows, protocol.TimelineRow{SessionID: session, Epoch: 1, Sequence: seq, Item: it})
					}
					return protocol.FetchTimelineResponse{SessionID: session, Epoch: 1, Direction: req.Direction, Rows: rows, HasOlder: rows[0].Sequence > 1,
						StartCursor: &protocol.TimelineCursor{Epoch: 1, Seq: rows[0].Sequence}, EndCursor: &protocol.TimelineCursor{Epoch: 1, Seq: end}}, ""
				})
			}, func(cx *core.Scope, s *state.AppState, _ *orderui.PhoneStudio) core.Node { return lunaPage(cx, s) })
			asked := func() (n int) {
				for _, raw := range r.host.got(protocol.MsgFetchTimelineReq) {
					if older(raw) {
						n++
					}
				}
				return n
			}
			r.Post(func() { r.s.Bots.SelectBot("luna"); r.s.RetryTimelineSync(session) })
			r.WaitUntil(10*time.Second, func() bool { return asked() >= c.want })
			if c.talks {
				r.WaitFor("text:Tidy up the house", 5*time.Second)
			}
			time.Sleep(200 * time.Millisecond)
			r.Settle()
			if got := asked(); got != c.want {
				t.Errorf("%d older pages were asked for, want %d", got, c.want)
			}
		})
	}
}
