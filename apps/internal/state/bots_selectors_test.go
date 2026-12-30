package state

import (
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestBotsStateSelectorsParity(t *testing.T) {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	defer cx.Dispose()
	s := NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1/ws", SkipFirstRun: true})
	info := s.ServerInfo.GetUntracked()
	info.Features.BotSessions = true
	info.Features.ProjectTeams = true
	s.ServerInfo.Set(info)
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)

	p1, p2 := "proj-1", "proj-2"
	bots := []protocol.Bot{
		{ID: "b3", Name: "Zeta", HomeSessionID: "home-b3", Order: 3, CreatedAt: now.Add(-3 * time.Minute)},
		{ID: "b1", Name: "Alpha", HomeSessionID: "home-b1", IsPrimary: true, Order: 1, CreatedAt: now.Add(-2 * time.Minute)},
		{ID: "b2", Name: "Beta", HomeSessionID: "home-b2", Order: 2, CreatedAt: now.Add(-1 * time.Minute)},
	}
	groups := []protocol.BotGroup{
		{ID: "g1", Name: "Team 1", ProjectID: &p1, MemberBotIDs: []string{"b2", "b1", "b3"}, LeadBotID: "b2"},
		{ID: "g2", Name: "Team 2", MemberBotIDs: []string{"b2"}},
	}
	sessions := []protocol.SessionSnapshot{
		{ID: "w1", Status: protocol.SessionStatusRunning, Labels: map[string]string{"kaji.bot_id": "b1", "kaji.bot_role": "worker"}, UpdatedAt: now.Add(-time.Minute)},
		{ID: "w2", Status: protocol.SessionStatusIdle, Labels: map[string]string{"kaji.bot_id": "b1", "kaji.bot_role": "worker"}, UpdatedAt: now},
		{ID: "ga1", Status: protocol.SessionStatusRunning, Labels: map[string]string{"kaji.bot_id": "b1", "kaji.bot_role": "group", "kaji.bot_group_id": "g1"}, UpdatedAt: now},
		{ID: "ga2", Status: protocol.SessionStatusIdle, PendingPermissions: []protocol.SessionPermissionRequest{{ID: "p"}}, Labels: map[string]string{"kaji.bot_id": "b2", "kaji.bot_role": "group", "kaji.bot_group_id": "g1"}, UpdatedAt: now},
		{ID: "gi1", Status: protocol.SessionStatusIdle, Labels: map[string]string{"kaji.bot_id": "b3", "kaji.bot_role": "group", "kaji.bot_group_id": "g1"}, UpdatedAt: now},
		{ID: "arch", Status: protocol.SessionStatusRunning, Archived: true, Labels: map[string]string{"kaji.bot_id": "b3", "kaji.bot_role": "group", "kaji.bot_group_id": "g1"}, UpdatedAt: now},
	}

	s.Bots.Bots.Set(bots)
	s.Bots.Groups.Set(groups)
	s.Sessions.Set(sessions)
	s.Bots.SelectedBotID.Set("b2")
	s.Bots.SelectedGroupID.Set("g1")

	sorted := s.Bots.SortedBots()
	var gotOrder []string
	for _, b := range sorted {
		gotOrder = append(gotOrder, b.ID)
	}
	if want := []string{"b1", "b2", "b3"}; !slices.Equal(gotOrder, want) {
		t.Fatalf("SortedBots = %v, want %v", gotOrder, want)
	}
	if got := s.Bots.SelectedBot(); got == nil || got.ID != "b2" {
		t.Fatalf("SelectedBot = %+v, want b2", got)
	}
	if got := s.Bots.PrimaryBot(); got == nil || got.ID != "b1" {
		t.Fatalf("PrimaryBot = %+v, want b1", got)
	}
	if got := s.Bots.ProjectBot(p1); got == nil || got.ID != "b2" {
		t.Fatalf("ProjectBot(p1) = %+v, want b2 (team lead)", got)
	}
	if got := s.Bots.ProjectBot(p2); got == nil || got.ID != "b1" {
		t.Fatalf("ProjectBot(p2) = %+v, want b1 (primary fallback)", got)
	}
	if got := s.Bots.SelectedGroup(); got == nil || got.ID != "g1" {
		t.Fatalf("SelectedGroup = %+v, want g1", got)
	}
	if got := s.Bots.ProjectTeam(p1); got == nil || got.ID != "g1" {
		t.Fatalf("ProjectTeam(p1) = %+v, want g1", got)
	}
	if got := s.Bots.ProjectTeam(p2); got != nil {
		t.Fatalf("ProjectTeam(p2) = %+v, want nil", got)
	}

	// ProjectBots puts lead first, then remaining members in SortedBots order.
	projBots := s.Bots.ProjectBots(p1)
	var projBotIDs []string
	for _, b := range projBots {
		projBotIDs = append(projBotIDs, b.ID)
	}
	if want := []string{"b2", "b1", "b3"}; !slices.Equal(projBotIDs, want) {
		t.Fatalf("ProjectBots(p1) = %v, want %v", projBotIDs, want)
	}

	// BotWorkers returns non-archived worker sessions matching kaji.bot_id & kaji.bot_role=="worker".
	workers := s.Bots.BotWorkers("b1")
	var workerIDs []string
	for _, w := range workers {
		workerIDs = append(workerIDs, w.ID)
	}
	if want := []string{"w1", "w2"}; !slices.Equal(workerIDs, want) {
		t.Fatalf("BotWorkers(b1) = %v, want %v", workerIDs, want)
	}

	// GroupActiveSessions excludes idle and archived sessions.
	active := s.Bots.GroupActiveSessions("g1")
	if len(active) != 2 {
		t.Fatalf("GroupActiveSessions(g1) len = %d, want 2 (%+v)", len(active), active)
	}
	if !s.Bots.GroupCanStop("g1") || s.Bots.GroupCanStop("g2") {
		t.Fatalf("GroupCanStop g1=%v g2=%v", s.Bots.GroupCanStop("g1"), s.Bots.GroupCanStop("g2"))
	}
	if !s.Bots.IsGroupBotActive("g1", "b1") || !s.Bots.IsGroupBotActive("g1", "b2") || s.Bots.IsGroupBotActive("g1", "b3") {
		t.Fatalf("IsGroupBotActive b1=%v b2=%v b3=%v",
			s.Bots.IsGroupBotActive("g1", "b1"),
			s.Bots.IsGroupBotActive("g1", "b2"),
			s.Bots.IsGroupBotActive("g1", "b3"))
	}

	// Mutating Sessions invalidates the memoized session index.
	sessions[2].Status = protocol.SessionStatusIdle
	sessions[3].PendingPermissions = nil
	s.Sessions.Set(slices.Clone(sessions))
	if s.Bots.GroupCanStop("g1") || len(s.Bots.GroupActiveSessions("g1")) != 0 {
		t.Fatalf("stale session index after mutation: canStop=%v active=%d", s.Bots.GroupCanStop("g1"), len(s.Bots.GroupActiveSessions("g1")))
	}
}
