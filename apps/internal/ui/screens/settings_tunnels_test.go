//go:build !js

package screens

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fakehost"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestAddedComputerKeepsTheNextOne types the address of the next computer while the first is still being added.
func TestAddedComputerKeepsTheNextOne(t *testing.T) {
	answer := make(chan struct{})
	r := fakehost.Start(t, func(h *fakehost.Host) {
		h.Answer(protocol.MsgHubAddHostReq, func(json.RawMessage) (any, string) {
			<-answer
			return protocol.ConnectedHost{ID: "attic", Name: "Attic"}, ""
		})
	}, settingsTunnelsAndHub)
	r.WaitFor("id:hub-add-host-btn", 5*time.Second)
	r.Type("id:hub-host-name-input", "Attic")
	r.Type("id:hub-host-url-input", "http://attic:6767")
	r.Press("id:hub-add-host-btn")
	r.WaitUntil(5*time.Second, func() bool { return len(r.Host.Got(protocol.MsgHubAddHostReq)) == 1 })
	r.Clear("id:hub-host-url-input")
	r.Type("id:hub-host-url-input", "http://cellar:6767")
	close(answer)
	r.WaitUntil(5*time.Second, func() bool { return r.Find("id:hub-host-name-input").Text != "Attic" })
	if got := r.Find("id:hub-host-url-input").Text; got != "http://cellar:6767" {
		t.Errorf("the address typed since is %q", got)
	}
}

// TestATunnelStartsOnce starts a tunnel, whose button waits until the host has answered, and starts it again after the host refused.
func TestATunnelStartsOnce(t *testing.T) {
	const start = "role:button Start"
	answer := make(chan struct{})
	r := fakehost.Start(t, func(h *fakehost.Host) {
		h.Always(protocol.MsgTunnelStatusReq, []protocol.TunnelStatus{{Provider: "cloudflare", Installed: true}})
		h.Answer(protocol.MsgTunnelStartReq, func(json.RawMessage) (any, string) {
			<-answer
			return nil, "no way out"
		})
	}, settingsTunnelsAndHub)
	r.WaitFor(start, 5*time.Second)
	r.Press(start)
	r.WaitUntil(5*time.Second, func() bool { return len(r.Host.Got(protocol.MsgTunnelStartReq)) == 1 })
	r.Settle()
	if !r.Find(start).Props.Busy {
		t.Error("the button does not show that the tunnel is being started")
		r.Press(start)
		r.Settle()
	}
	close(answer)
	r.WaitFor("text:/no way out/", 5*time.Second)
	if n := len(r.Host.Got(protocol.MsgTunnelStartReq)); n != 1 {
		t.Errorf("the tunnel was started %d times", n)
	}
	r.Press(start)
	r.WaitUntil(5*time.Second, func() bool { return len(r.Host.Got(protocol.MsgTunnelStartReq)) == 2 })
}

// TestTunnelsSayThatNothingIsConnected checks the other computers without a connection.
func TestTunnelsSayThatNothingIsConnected(t *testing.T) {
	r, s := startAway(t, settingsTunnelsAndHub)
	r.Press("id:hub-probe-btn")
	r.Settle()
	if !r.Exists("text:" + locales.DaemonNotConnected(s.Scope)) {
		t.Error("nothing says why nothing happens")
	}
}

// TestAWebhookNeedsOnlyItsAddress saves a webhook without a token, which did nothing, and refuses a second one for the address and what is no address. The list shows no token.
func TestAWebhookNeedsOnlyItsAddress(t *testing.T) {
	const address = "https://hooks.example.com/notify"
	var kept []protocol.PushDevice
	r := fakehost.Start(t, func(h *fakehost.Host) {
		h.Answer(protocol.MsgPushListReq, func(json.RawMessage) (any, string) { return kept, "" })
		h.Answer(protocol.MsgPushRegisterReq, func(raw json.RawMessage) (any, string) {
			var d protocol.PushDevice
			if err := json.Unmarshal(raw, &d); err != nil {
				return nil, err.Error()
			}
			kept = append(kept, d)
			return d, ""
		})
	}, settingsTunnelsAndHub)
	r.WaitFor("id:push-save", 5*time.Second)
	if r.Enabled("id:push-save") {
		t.Error("an empty form can be saved")
	}
	save := func(address string) {
		t.Helper()
		r.Clear("id:push-webhook-input")
		r.Type("id:push-webhook-input", address)
		r.Press("id:push-save")
	}
	save("hooks.example.com")
	r.WaitFor("text:"+locales.PhNotifyPushBad(r.State.Scope), 5*time.Second)
	save(address)
	r.WaitFor(`text:/^hooks\.example\.com$/`, 5*time.Second)
	sent := r.Host.Got(protocol.MsgPushRegisterReq)
	if len(sent) != 1 || kept[0].EndpointURL != address || kept[0].Platform != "webhook" || kept[0].Token == "" {
		t.Fatalf("the host was asked for %+v", kept)
	}
	if r.Exists("text:" + kept[0].Token) {
		t.Error("the list shows a whole token")
	}
	save(address)
	r.WaitFor("text:"+locales.PushWebhookTwice(r.State.Scope), 5*time.Second)
	if n := len(r.Host.Got(protocol.MsgPushRegisterReq)); n != 1 {
		t.Errorf("the address was registered %d times", n)
	}
}
