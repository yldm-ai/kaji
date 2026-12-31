//go:build !js

package workspace

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fakehost"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestBackgroundOutputGoesOnOnceConnected shows the output of background work before the app has reached its host.
func TestBackgroundOutputGoesOnOnceConnected(t *testing.T) {
	said := ""
	r := fakehost.Start(t, func(h *fakehost.Host) {
		h.Always(protocol.MsgBackgroundWorkOutputReq, protocol.BackgroundWorkOutputResponse{Output: "12 tests passed\n"})
	}, func(cx *core.Scope, s *state.AppState) core.Node {
		s.LoadBackgroundOutput("s", "tests", func(_ protocol.BackgroundWorkOutputResponse, err error) {
			if err != nil {
				said = err.Error()
			}
		})
		return BackgroundOutput(cx, s, "s", "tests")
	})
	if said == "" {
		t.Error("nothing says that the output cannot be read yet")
	}
	for range 3 {
		r.Advance(2 * time.Second)
		r.Settle()
	}
	r.WaitFor("text:/12 tests passed/", 5*time.Second)
}
