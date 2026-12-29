package navigation_test

import (
	"encoding/json"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/companion/internal/phone/navigation"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Going back to a bot or a group loads what its page shows, which was another one's meanwhile.
func TestPhoneBackToABotLoadsItAgain(t *testing.T) {
	var mu sync.Mutex
	asked := map[string][]string{} // whose memory was read, by the kind of the request
	ready := make(chan struct{})
	close(ready)
	url := answeringHost(t, "one", ready, map[string]any{
		protocol.MsgBotListReq:           map[string]any{"bots": []protocol.Bot{{ID: "luna", IsPrimary: true}, {ID: "otto"}}},
		protocol.MsgBotGroupListReq:      map[string]any{"groups": []protocol.BotGroup{{ID: "docs"}, {ID: "ops"}}},
		protocol.MsgBotMemoryGetReq:      protocol.BotMemorySnapshot{},
		protocol.MsgBotGroupMemoryGetReq: protocol.BotGroupMemorySnapshot{},
	}, func(req protocol.SessionMessage) {
		if req.Type != protocol.MsgBotMemoryGetReq && req.Type != protocol.MsgBotGroupMemoryGetReq {
			return
		}
		var of struct {
			BotID   string `json:"botId"`
			GroupID string `json:"groupId"`
		}
		_ = json.Unmarshal(req.Data, &of)
		mu.Lock()
		defer mu.Unlock()
		asked[req.Type] = append(asked[req.Type], of.BotID+of.GroupID)
	})
	var s *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: url, SkipFirstRun: true})
		navigation.Mount(s)
		return core.View{}
	}, nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone))
	app.WaitUntil(10*time.Second, func() bool {
		return len(s.Sessions.GetUntracked()) == 1 && len(s.Bots.Bots.GetUntracked()) == 2 && len(s.Bots.Groups.GetUntracked()) == 2
	})
	app.Settle()
	loaded := func(kind string, want ...string) {
		t.Helper()
		app.WaitUntil(5*time.Second, func() bool {
			mu.Lock()
			defer mu.Unlock()
			return slices.Equal(asked[kind], want)
		})
		app.Settle()
	}
	goBack := func() {
		t.Helper()
		var went bool
		app.Post(func() { went = navigation.Of(s.Shell).MobileBack() })
		app.Settle()
		if !went {
			t.Fatal("back should have gone somewhere")
		}
	}
	app.Post(func() { s.Bots.SelectBot("luna") })
	loaded(protocol.MsgBotMemoryGetReq, "luna")
	app.Post(func() { s.Bots.SelectBot("otto") })
	loaded(protocol.MsgBotMemoryGetReq, "luna", "otto")
	goBack()
	if got := s.Bots.SelectedBotID.GetUntracked(); got != "luna" {
		t.Fatalf("back shows %q", got)
	}
	loaded(protocol.MsgBotMemoryGetReq, "luna", "otto", "luna")

	app.Post(func() { s.Bots.SelectGroup("docs") })
	loaded(protocol.MsgBotGroupMemoryGetReq, "docs")
	app.Post(func() { s.Bots.SelectGroup("ops") })
	loaded(protocol.MsgBotGroupMemoryGetReq, "docs", "ops")
	app.Post(func() { s.Bots.ActiveGroupTab.Set(state.BotGroupTabMemory) })
	goBack()
	if got := s.Bots.SelectedGroupID.GetUntracked(); got != "docs" {
		t.Fatalf("back shows %q", got)
	}
	loaded(protocol.MsgBotGroupMemoryGetReq, "docs", "ops", "docs")
	if got := s.Bots.ActiveGroupTab.GetUntracked(); got != state.BotGroupTabMemory {
		t.Errorf("back went to the tab %q", got)
	}
}
