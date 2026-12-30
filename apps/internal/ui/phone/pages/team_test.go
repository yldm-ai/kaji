//go:build (darwin && !ios) || windows || (linux && !android)

package pages

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Tapping a bot in Team opens its conversation, also after its Activity tab was the last one looked at.
func TestTeamTapOpensTheBotsConversation(t *testing.T) {
	for name, c := range map[string]struct {
		staff []protocol.StudioEmployee
		row   string
	}{
		"a bot":                 {row: "id:bots-hub-row-luna"},
		"a bot who is on staff": {staff: []protocol.StudioEmployee{{ID: "luna", Name: "Luna", Room: "engineering"}}, row: "id:team-person-luna"},
	} {
		t.Run(name, func(t *testing.T) {
			r := startPhoneHost(t, []protocol.SessionSnapshot{controlTalk("a", 10, controlWorks)}, func(h *phoneHost) {
				h.always(protocol.MsgBotListReq, map[string]any{"bots": []protocol.Bot{{ID: "luna", Name: "Luna", Handle: "luna", Provider: "codex", HomeSessionID: "session-a"}}})
				h.always(protocol.MsgStudioStaffReq, append([]protocol.StudioEmployee{}, c.staff...))
			}, PhoneTeam)
			r.WaitFor(c.row, 5*time.Second)
			r.s.Bots.ActiveTab.Set(state.BotTabActivity)
			r.Press(c.row)
			r.Settle()
			if nav, bot, tab := r.s.ActiveNav.Get(), r.s.Bots.SelectedBotID.Get(), r.s.Bots.ActiveTab.Get(); nav != state.NavBotHub || bot != "luna" || tab != state.BotTabMessages {
				t.Fatalf("the tap led to nav %q, bot %q, tab %q", nav, bot, tab)
			}
		})
	}
}
