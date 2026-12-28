package state

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestGroupCanStop(t *testing.T) {
	reset := time.Now().Add(time.Hour)
	for name, c := range map[string]struct {
		session protocol.SessionSnapshot
		want    bool
	}{
		"at work":                    {protocol.SessionSnapshot{Status: protocol.SessionStatusRunning}, true},
		"waits for what it started":  {protocol.SessionSnapshot{Status: protocol.SessionStatusIdle, WaitingOn: &protocol.SessionWaitingOn{}}, true},
		"waits for its usage limit":  {protocol.SessionSnapshot{Status: protocol.SessionStatusError, UsageLimit: &protocol.SessionUsageLimit{AutoResume: true, ResetAt: &reset}}, true},
		"stays at its usage limit":   {protocol.SessionSnapshot{Status: protocol.SessionStatusError, UsageLimit: &protocol.SessionUsageLimit{ResetAt: &reset}}, false},
		"is done":                    {protocol.SessionSnapshot{Status: protocol.SessionStatusIdle}, false},
		"was archived while waiting": {protocol.SessionSnapshot{Status: protocol.SessionStatusIdle, Archived: true, WaitingOn: &protocol.SessionWaitingOn{}}, false},
	} {
		c.session.Labels = map[string]string{"kaji.bot_role": "group", "kaji.bot_group_id": "g1"}
		var s *AppState
		nsgotest.Start(t, func(cx *core.Scope) core.Node {
			s = &AppState{Scope: cx, Sessions: core.NewSignalFunc(cx, []protocol.SessionSnapshot{c.session}, nil)}
			s.Bots = &BotsState{app: s}
			return core.View{}
		})
		if got := s.Bots.GroupCanStop("g1"); got != c.want {
			t.Errorf("a bot that %s: %v", name, got)
		}
		if s.Bots.GroupCanStop("g2") {
			t.Errorf("a bot that %s counts for another group", name)
		}
	}
}
