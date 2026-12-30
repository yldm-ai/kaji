//go:build !js

package screens

import (
	"fmt"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/hostview"
	"github.com/yldm-ai/kaji/apps/internal/ui/screens/settingsdata"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// BenchmarkUsageScreenUpdate measures reactive updates of the Usage Quotas screen across 10 providers.
func BenchmarkUsageScreenUpdate(b *testing.B) {
	now := time.Now()
	snaps := make([]protocol.UsageSnapshot, 10)
	for i := range snaps {
		snaps[i] = protocol.UsageSnapshot{
			Provider:    fmt.Sprintf("prov-%02d", i),
			Label:       fmt.Sprintf("Provider %02d", i),
			Status:      "ok",
			Plan:        "pro",
			UsedPercent: float64(20 + i*7),
			CostUSD:     float64(i+1) * 1.25,
			InputTokens: int64(100000 * (i + 1)),
			OutputToken: int64(25000 * (i + 1)),
			Sessions:    10 + i,
			FetchedAt:   now,
		}
	}
	var s *state.AppState
	app := nsgotest.Start(b, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.UsageSnapshots.Set(snaps)
		return usageQuotas(cx, s)
	}, nsgotest.Size(820, 720), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.Settle()

	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		next := make([]protocol.UsageSnapshot, len(snaps))
		copy(next, snaps)
		next[0].InputTokens += int64(1000 + i)
		next[0].CostUSD += 0.01 * float64(i%10)
		app.Post(func() { s.UsageSnapshots.Set(next) })
		app.Settle()
	}
}

// BenchmarkSettingsBackupModelsUpdate measures reactive updates of Settings backup models across 20 ready providers (300 models).
func BenchmarkSettingsBackupModelsUpdate(b *testing.B) {
	provs := make([]protocol.ProviderSnapshotEntry, 20)
	for i := range provs {
		models := make([]protocol.AgentModelDefinition, 15)
		for j := range models {
			models[j] = protocol.AgentModelDefinition{ID: fmt.Sprintf("m-%d-%d", i, j), Label: fmt.Sprintf("Model %d.%d", i, j)}
		}
		provs[i] = protocol.ProviderSnapshotEntry{
			Provider: fmt.Sprintf("prov-%02d", i),
			Label:    fmt.Sprintf("Provider %02d", i),
			Enabled:  true,
			Status:   protocol.ProviderStatusReady,
			Models:   models,
		}
	}
	var s *state.AppState
	app := nsgotest.Start(b, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		info := s.ServerInfo.GetUntracked()
		info.Features.BackupModels = true
		s.ServerInfo.Set(info)
		s.Providers.Set(provs)
		cfg := s.DaemonConfig.GetUntracked()
		cfg.BackupModels = []protocol.BackupModel{{Provider: "prov-00", Model: "m-0-0"}, {Provider: "prov-01", Model: "m-1-0"}}
		s.DaemonConfig.Set(cfg)
		return settingsBackupModels(cx, s)
	}, nsgotest.Size(800, 700), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.Settle()

	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		cfg := s.DaemonConfig.GetUntracked()
		if i%2 == 0 {
			cfg.BackupModels = []protocol.BackupModel{{Provider: "prov-01", Model: "m-1-0"}, {Provider: "prov-00", Model: "m-0-0"}}
		} else {
			cfg.BackupModels = []protocol.BackupModel{{Provider: "prov-00", Model: "m-0-0"}, {Provider: "prov-01", Model: "m-1-0"}}
		}
		app.Post(func() { s.DaemonConfig.Set(cfg) })
		app.Settle()
	}
}

// BenchmarkQuickTaskDispatchBar measures quick-task / Home dispatchBar reactive updates with 100 projects and 15 providers.
func BenchmarkQuickTaskDispatchBar(b *testing.B) {
	projects := make([]protocol.Project, 100)
	for i := range projects {
		projects[i] = protocol.Project{ID: fmt.Sprintf("proj-%03d", i), Name: fmt.Sprintf("Project %03d", i), Path: fmt.Sprintf("/repo/proj-%03d", i), IsGitRepo: true}
	}
	provs := make([]protocol.ProviderSnapshotEntry, 15)
	for i := range provs {
		models := make([]protocol.AgentModelDefinition, 10)
		for j := range models {
			models[j] = protocol.AgentModelDefinition{ID: fmt.Sprintf("model-%d-%d", i, j), Label: fmt.Sprintf("Model %d.%d", i, j)}
		}
		provs[i] = protocol.ProviderSnapshotEntry{
			Provider: fmt.Sprintf("prov-%02d", i),
			Label:    fmt.Sprintf("Provider %02d", i),
			Enabled:  true,
			Status:   protocol.ProviderStatusReady,
			Models:   models,
		}
	}
	var s *state.AppState
	app := nsgotest.Start(b, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.Projects.Set(projects)
		s.Providers.Set(provs)
		return DispatchForm(cx, s, &core.Ref{}, true, true, func(bool) {})
	}, nsgotest.Size(720, 520), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.Settle()

	drafts := []string{"f", "fi", "fix", "fix ", "fix a", "fix au", "fix aut", "fix auth"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		d := drafts[i%len(drafts)]
		app.Post(func() { s.Home.SetDraft(d) })
		app.Settle()
	}
}

func TestPass4ScreensParity(t *testing.T) {
	// 1. fleetSessionNeedsInputPtr parity vs protocol.SessionNeedsInput.
	for _, a := range []protocol.SessionSnapshot{
		{ID: "a"},
		{ID: "b", PendingPermissions: []protocol.SessionPermissionRequest{{ID: "p"}}},
		{ID: "c", PendingQuestions: []protocol.SessionQuestionRequest{{ID: "q"}}},
		{ID: "d", AttentionRequired: true, AttentionReason: protocol.AttentionPermission},
		{ID: "e", AttentionRequired: true, AttentionReason: protocol.AttentionError},
	} {
		if got, want := fleetSessionNeedsInputPtr(&a), protocol.SessionNeedsInput(a); got != want {
			t.Errorf("fleetSessionNeedsInputPtr(%s) = %v, want %v", a.ID, got, want)
		}
	}

}

func TestPass6ScreensParity(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	a := protocol.UsageSnapshot{
		Provider: "claude", Label: "Claude", Status: "ok", Plan: "pro",
		UsedPercent: 42, CostUSD: 1.5, InputTokens: 100, OutputToken: 50, Sessions: 3,
		Metrics:   []protocol.UsageMetric{{ID: "five_hour", Label: "5h", UsedPercent: 42}},
		FetchedAt: now,
	}
	b := a
	b.Metrics = append([]protocol.UsageMetric(nil), a.Metrics...)
	if !state.EqualUsageSnapshot(a, b) {
		t.Fatalf("expected equalUsageSnapshot(a, b) == true")
	}
	b.Metrics[0].UsedPercent = 43
	if state.EqualUsageSnapshot(a, b) {
		t.Fatalf("expected equalUsageSnapshot(a, b) == false after metric change")
	}
}

func TestPass7HostStateAndFleetStatsParity(t *testing.T) {
	now := time.Now()
	hosts := []state.HostEntry{
		{ID: "h0", Name: "Active", URL: "ws://10.0.0.1:6767/ws"},
		{ID: "h1", Name: "Online", URL: "ws://10.0.0.2:6767/ws"},
		{ID: "h2", Name: "Dialing", URL: "ws://10.0.0.3:6767/ws"},
		{ID: "h3", Name: "Offline", URL: "ws://10.0.0.4:6767/ws"},
	}
	remotes := map[string]state.RemoteHost{
		"h1": {ID: "h1", Status: state.RemoteOnline},
		"h3": {ID: "h3", Status: state.RemoteOffline, Lost: now.Add(-5 * time.Minute)},
	}
	dialing := map[string]bool{"h2": true}

	var s *state.AppState
	var idx *settingsdata.HostListIndex
	stateFns := make(map[string]func() hostview.State, len(hosts))
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.Hosts.Set(hosts)
		s.ActiveHostID.Set("h0")
		s.ConnStatus.Set("connected")
		s.RemoteSessions.Set(remotes)
		s.DialingHosts.Set(dialing)
		idx = settingsdata.NewHostListIndex(cx, s)
		for _, h := range hosts {
			stateFns[h.ID] = idx.StateFor(cx, h.ID)
		}
		return core.View{}
	}, nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.Settle()

	app.Post(func() {
		for _, h := range hosts {
			if got, want := stateFns[h.ID](), hostview.StateOf(s, h); got != want {
				t.Errorf("initial %s: stateFor = %+v, want %+v", h.ID, got, want)
			}
		}
		next := map[string]state.RemoteHost{
			"h1": {ID: "h1", Status: state.RemoteOffline, Lost: now.Add(-time.Minute)},
			"h3": {ID: "h3", Status: state.RemoteOnline},
		}
		s.RemoteSessions.Set(next)
	})
	app.Settle()

	app.Post(func() {
		for _, h := range hosts {
			if got, want := stateFns[h.ID](), hostview.StateOf(s, h); got != want {
				t.Errorf("updated %s: stateFor = %+v, want %+v", h.ID, got, want)
			}
		}
	})
	app.Settle()

	// Verify fillFleetSessionStats handles both grouped and interleaved sessions identically.
	grouped := []protocol.SessionSnapshot{
		{ID: "a1", WorkspaceID: "w1", Status: protocol.SessionStatusRunning},
		{ID: "a2", WorkspaceID: "w1", Status: protocol.SessionStatusIdle, LastSequence: 2},
		{ID: "b1", WorkspaceID: "w2", Status: protocol.SessionStatusIdle, PendingPermissions: []protocol.SessionPermissionRequest{{ID: "p"}}},
		{ID: "b2", WorkspaceID: "w2", Status: protocol.SessionStatusIdle, Archived: true},
	}
	interleaved := []protocol.SessionSnapshot{grouped[0], grouped[2], grouped[1], grouped[3]}
	sg := BuildFleetSessionStats(grouped)
	si := BuildFleetSessionStats(interleaved)
	for _, wsID := range []string{"w1", "w2"} {
		if sg[wsID] != si[wsID] {
			t.Errorf("%s: grouped %+v != interleaved %+v", wsID, sg[wsID], si[wsID])
		}
	}
}

func BenchmarkBotRows_MessagesAndActivity_1000Rows(b *testing.B) {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	b.Cleanup(cx.Dispose)
	s := state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1/ws", SkipFirstRun: true})
	bot := protocol.Bot{ID: "bot-1", Name: "Ada", HomeSessionID: "se-bot-1"}
	rows := make([]protocol.TimelineRow, 1000)
	for i := range rows {
		r := protocol.TimelineRow{SessionID: bot.HomeSessionID, Sequence: int64(i + 1), Retired: i%20 == 0}
		switch i % 5 {
		case 0:
			r.Item = protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: "Check the build status"}
		case 1:
			r.Item = protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: "Build is green across all targets."}
		case 2, 3:
			r.Item = protocol.TimelineItem{Type: protocol.TimelineToolCall, ToolName: "Read"}
		case 4:
			r.Item = protocol.TimelineItem{Type: protocol.TimelineReasoning, Text: "Thinking..."}
		}
		rows[i] = r
	}
	s.TimelineSignal(bot.HomeSessionID).Set(rows)

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		all := BotRows(s, bot)
		msgs := BotMessageRows(s, bot)
		acts := BotActivityRows(s, bot)
		if len(all) == 0 || len(msgs) == 0 || len(acts) == 0 {
			b.Fatal("empty bot rows")
		}
	}
}
