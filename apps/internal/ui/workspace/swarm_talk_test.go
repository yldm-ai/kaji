//go:build !js

package workspace

import (
	"encoding/json"
	"slices"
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

// TestSwarmMessageKeepsItsReader writes to one worker, which is done before the message goes: it must not go to all the others instead.
func TestSwarmMessageKeepsItsReader(t *testing.T) {
	task := func(id, state string) protocol.SwarmTaskState {
		return protocol.SwarmTaskState{TaskID: id, Title: "Task " + id, State: state}
	}
	var swarm *core.Signal[protocol.SwarmInfo]
	r := fakehost.Start(t, func(h *fakehost.Host) {
		h.Answer(protocol.MsgSwarmMessageReq, func(json.RawMessage) (any, string) {
			return protocol.SwarmMessageResponse{}, "the task is done already"
		})
	}, func(cx *core.Scope, s *state.AppState) core.Node {
		swarm = core.NewSignalFunc(cx, protocol.SwarmInfo{ID: "one", Tasks: []protocol.SwarmTaskState{task("a", protocol.SwarmStateRunning), task("b", protocol.SwarmStateRunning)}}, nil)
		return SwarmTalk(cx, s, swarm.Get)
	})
	r.Post(func() {
		info := r.State.ServerInfo.GetUntracked()
		info.Features.SwarmMessages = true
		r.State.ServerInfo.Set(info)
	})
	r.WaitFor("id:swarm-message-to", 5*time.Second)
	r.Press("id:swarm-message-to")
	r.WaitFor("id:swarm-message-to-a", 5*time.Second)
	r.Press("id:swarm-message-to-a")
	r.Type("id:swarm-message-text", "Drop your branch")
	r.Post(func() {
		swarm.Set(protocol.SwarmInfo{ID: "one", Tasks: []protocol.SwarmTaskState{task("a", protocol.SwarmStateDone), task("b", protocol.SwarmStateRunning)}})
	})
	r.Settle()
	r.Press("id:swarm-message-send")
	r.WaitFor("text:/the task is done already/", 5*time.Second)
	got := r.Host.Got(protocol.MsgSwarmMessageReq)
	if len(got) != 1 {
		t.Fatalf("the message went %d times", len(got))
	}
	var req protocol.SwarmMessageRequest
	if err := json.Unmarshal(got[0], &req); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(req.To, []string{"a"}) {
		t.Errorf("the message for a went to %q", req.To)
	}
	if text := r.Find("id:swarm-message-text").Text; text != "Drop your branch" {
		t.Errorf("after the refusal the field reads %q", text)
	}
}
