//go:build (darwin && !ios) || windows || (linux && !android)

package pages

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/state"
	orderui "github.com/yldm-ai/kaji/apps/internal/ui/phone/orders"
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

// The numbers on a project's card and on its page follow the work in it.
func TestTeamProjectCountsItsWork(t *testing.T) {
	for place, page := range map[string]func(*core.Scope, *state.AppState, *orderui.PhoneStudio) core.Node{
		"id:team-project-kaji": PhoneTeam,
		"id:team-project-detail-kaji": func(cx *core.Scope, app *state.AppState, s *orderui.PhoneStudio) core.Node {
			return PhoneTeamDetail(cx, app, s, teamProjectPrefix+"kaji")
		},
	} {
		t.Run(place, func(t *testing.T) {
			r := startPhoneHost(t, []protocol.SessionSnapshot{controlTalk("a", 10, controlWorks)}, nil, page)
			r.WaitFor(place+" >> text:1 session", 5*time.Second)
			r.s.Workspaces.Set(append([]protocol.Workspace{{ID: "b", ProjectID: "kaji"}}, r.s.Workspaces.GetUntracked()...))
			r.WaitFor(place+" >> text:2 sessions", 5*time.Second)
		})
	}
}
