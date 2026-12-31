//go:build !js

package screens

import (
	"encoding/json"
	"testing"
	"time"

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
