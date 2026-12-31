//go:build !js

package workspace

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fakehost"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestSwarmMessageGoesOnce sends a message to the workers of a swarm, with a key and with the button, while the host still takes the first, which it refuses.
func TestSwarmMessageGoesOnce(t *testing.T) {
	answer := make(chan string)
	r := fakehost.Start(t, func(h *fakehost.Host) {
		h.Answer(protocol.MsgSwarmMessageReq, func(json.RawMessage) (any, string) { return protocol.SwarmMessageResponse{}, <-answer })
	}, func(cx *core.Scope, s *state.AppState) core.Node {
		return SwarmTalk(cx, s, func() protocol.SwarmInfo { return protocol.SwarmInfo{ID: "one"} })
	})
	r.Post(func() {
		info := r.State.ServerInfo.GetUntracked()
		info.Features.SwarmMessages = true
		r.State.ServerInfo.Set(info)
	})
	sent := func() int { return len(r.Host.Got(protocol.MsgSwarmMessageReq)) }
	r.WaitFor("id:swarm-message-text", 5*time.Second)
	r.Type("id:swarm-message-text", "Stop at the tests")
	r.Press("id:swarm-message-send")
	r.WaitUntil(5*time.Second, func() bool { return sent() == 1 })
	if r.Enabled("id:swarm-message-send") {
		t.Error("the message can be sent again while it is on its way")
	}
	r.Focus("id:swarm-message-text")
	r.Key("enter")
	r.Settle()
	answer <- "the swarm is busy"
	r.WaitFor("text:/the swarm is busy/", 5*time.Second)
	r.Settle()
	if n := sent(); n != 1 {
		t.Fatalf("the message went %d times", n)
	}
	if got := r.Find("id:swarm-message-text").Text; got != "Stop at the tests" {
		t.Errorf("after the refusal the field reads %q", got)
	}
	r.Press("id:swarm-message-send")
	answer <- ""
	r.WaitUntil(5*time.Second, func() bool { return r.Find("id:swarm-message-text").Text == "" })
}
