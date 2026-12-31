//go:build !js

package automation

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fakehost"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestMain(m *testing.M) { nsgotest.Main(m) }

// A save that fails over a connection that was replaced meanwhile says so, and the draft stays.
func TestFailedSaveIsShownAfterAReconnect(t *testing.T) {
	const wait = 20 * time.Second
	// The first connection never answers the save.
	held := make(chan struct{})
	defer close(held)
	r := fakehost.Start(t, func(h *fakehost.Host) {
		h.Always(protocol.MsgFetchWorkspacesReq, []protocol.Workspace{{ID: "main", ProjectID: "kaji", Cwd: "/kaji", Title: "Main"}})
		h.Answer(protocol.MsgWorkflowSaveReq, func(json.RawMessage) (any, string) {
			<-held
			return nil, "disk full"
		})
	}, func(cx *core.Scope, a *state.AppState) core.Node { return New(cx).Page(cx, a) })
	r.WaitFor("id:automation-name", wait)
	r.Type("id:automation-name", "Delivery check")
	r.Press("id:automation-gate")
	r.WaitFor("id:step-2-text", wait)
	r.Press("id:step-1-remove")
	r.Type("id:step-2-text", "Ready for review?")
	r.WaitUntil(wait, func() bool { return r.Enabled("id:automation-save") })
	r.Press("id:automation-save")
	r.WaitUntil(wait, func() bool { return len(r.Host.Got(protocol.MsgWorkflowSaveReq)) == 1 })
	lost := r.State.Client()
	r.Post(r.State.Reconnect)
	r.WaitUntil(wait, func() bool { now := r.State.Client(); return now != nil && now != lost })
	r.WaitFor("text:The connection was lost before the computer answered.", wait)
	if got := r.Find("id:automation-name").Text; got != "Delivery check" {
		t.Errorf("the draft reads %q", got)
	}
}
