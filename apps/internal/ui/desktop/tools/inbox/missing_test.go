//go:build !js

package inbox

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

// A computer that does not say which sessions it has is no computer without requests.
func TestInboxNamesComputersThatDidNotAnswer(t *testing.T) {
	r := fakehost.Start(t, func(h *fakehost.Host) {
		h.Answer(protocol.MsgControlSessionsReq, func(json.RawMessage) (any, string) { return nil, "database is locked" })
	}, func(cx *core.Scope, app *state.AppState) core.Node { return New(cx).Page(cx, app) })
	r.Press("id:inbox-refresh")
	r.WaitFor("id:inbox-missing", 10*time.Second)
}
