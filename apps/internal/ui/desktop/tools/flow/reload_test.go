//go:build !js

package flow

import (
	"encoding/json"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fakehost"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestMain(m *testing.M) { nsgotest.Main(m) }

// One request that a busy computer does not answer leaves no board without a way to ask again.
func TestBoardThatCouldNotBeReadIsAskedForAgain(t *testing.T) {
	var mended atomic.Bool
	r := fakehost.Start(t, func(h *fakehost.Host) {
		h.Answer(protocol.MsgBoardListReq, func(json.RawMessage) (any, string) {
			if !mended.Load() {
				return nil, "database is locked"
			}
			return protocol.BoardListResponse{Boards: []protocol.Board{{ID: "main", ProjectID: "kaji", Name: "Main"}}}, ""
		})
	}, func(cx *core.Scope, a *state.AppState) core.Node { return NewBoard(cx).Page(cx, a) })
	const wait = 10 * time.Second
	r.WaitFor("id:flow-reload", wait)
	mended.Store(true)
	r.Press("id:flow-reload")
	r.WaitUntil(wait, func() bool { return r.Enabled("id:flow-new") })
	if r.Exists("id:flow-reload") {
		t.Error("the board that is there still offers to be read again")
	}
}
