//go:build !js

package screens

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fakehost"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Team has the projects first and the bots and groups below them, each with what stands there while there are none.
func TestTeamHasTheProjectsAndThenTheBots(t *testing.T) {
	bot := protocol.Bot{ID: "luna", Name: "Luna", Handle: "luna", Provider: "codex"}
	primary := protocol.Bot{ID: "kaji", Name: "Kaji", Handle: "kaji", Provider: "codex", IsPrimary: true}
	group := protocol.BotGroup{ID: "docs", Name: "Docs", MemberBotIDs: []string{"luna"}}
	for name, c := range map[string]struct {
		projects    []protocol.Project
		bots        []protocol.Bot
		groups      []protocol.BotGroup
		has, hasNot []string
	}{
		"projects and bots":  {[]protocol.Project{{ID: "kaji", Name: "kaji"}}, []protocol.Bot{bot}, []protocol.BotGroup{group}, []string{"team-project-kaji", "bots-hub-row-luna", "bots-hub-group-docs", "bots-header-new-btn", "bots-header-new-group-btn"}, []string{"team-project-empty", "bots-empty-state", "bots-first-team"}},
		"the main bot alone": {[]protocol.Project{{ID: "kaji", Name: "kaji"}}, []protocol.Bot{primary}, nil, []string{"team-project-kaji", "bots-hub-row-kaji", "bots-first-team"}, []string{"bots-empty-state"}},
		"projects alone":     {[]protocol.Project{{ID: "kaji", Name: "kaji"}}, nil, nil, []string{"team-project-kaji", "bots-empty-state"}, []string{"team-project-empty", "bots-hub-list"}},
		"bots alone":         {nil, []protocol.Bot{bot}, nil, []string{"team-project-empty", "bots-hub-row-luna"}, []string{"team-project-grid", "bots-empty-state"}},
		"nothing":            {nil, nil, nil, []string{"team-project-empty", "bots-empty-state"}, []string{"team-project-grid", "bots-hub-list"}},
	} {
		t.Run(name, func(t *testing.T) {
			r := fakehost.Start(t, func(h *fakehost.Host) {
				h.Always(protocol.MsgBotListReq, map[string]any{"bots": append([]protocol.Bot{}, c.bots...)})
				h.Always(protocol.MsgBotGroupListReq, map[string]any{"groups": append([]protocol.BotGroup{}, c.groups...)})
			}, BotsScreen)
			r.State.Projects.Set(c.projects)
			for _, id := range c.has {
				r.WaitFor("id:team-project-hub >> id:"+id, 5*time.Second)
			}
			for _, id := range c.hasNot {
				if r.Exists("id:" + id) {
					t.Errorf("%s is shown", id)
				}
			}
			if top, below := r.Find("id:"+c.has[0]).Bounds(), r.Find("id:"+c.has[1]).Bounds(); top.Origin.Y+top.Size.Height > below.Origin.Y {
				t.Errorf("%s ends at %v, %s starts at %v", c.has[0], top.Origin.Y+top.Size.Height, c.has[1], below.Origin.Y)
			}
		})
	}
}

// The numbers on a project's card follow the work in it, and its words the language of the app.
func TestTeamProjectCardCountsItsWork(t *testing.T) {
	r := fakehost.Start(t, nil, BotsScreen, nsgotest.Environment(core.Environment{Locale: "ja"}))
	r.WaitFor("id:team-project-kaji >> text:0 セッション", 5*time.Second)
	r.State.Workspaces.Set([]protocol.Workspace{{ID: "w", ProjectID: "kaji"}})
	r.WaitFor("id:team-project-kaji >> text:1 セッション", 5*time.Second)
	r.WaitFor("id:team-header-import-btn >> text:GitHub からインポート", 5*time.Second)
}
