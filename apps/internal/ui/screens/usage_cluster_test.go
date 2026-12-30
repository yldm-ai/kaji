//go:build !js

package screens

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestDesktopUsageDefaultsToAllComputersAndShowsClusterMachines(t *testing.T) {
	var s *state.AppState
	r := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1/ws", SkipFirstRun: true})
		return UsageDialog(cx, s)
	}, nsgotest.Size(1280, 900), nsgotest.Environment(core.Environment{Locale: "en", Idiom: core.IdiomDesktop}))
	r.Settle()

	cpuLocal := 12.0
	cpuRemote := 48.0
	r.Post(func() {
		s.ServerInfo.Set(protocol.ServerInfoPayload{ServerID: "srv-local", Hostname: "LocalMac"})
		s.UsageSnapshots.Set([]protocol.UsageSnapshot{
			{
				Provider:    "codex",
				Label:       "Codex",
				Status:      "ok",
				Sessions:    2,
				InputTokens: 1000,
				OutputToken: 500,
				CostUSD:     1.25,
			},
		})
		s.RemoteSessions.Set(map[string]state.RemoteHost{
			"build": {
				ID:     "build",
				Name:   "BuildBox",
				Status: state.RemoteOnline,
				Projects: []protocol.Project{
					{ID: "proj-remote", Name: "ClusterRepo"},
				},
				Workspaces: []protocol.Workspace{
					{ID: "ws-remote", ProjectID: "proj-remote", Title: "Remote Build"},
				},
			},
			"offline": {
				ID:     "offline",
				Name:   "SleepingBox",
				Status: state.RemoteOffline,
			},
		})
		s.Resources.Fleet.Machines.Set(map[string]state.HostMachine{
			"":      {Status: &protocol.MachineStatus{CPUBusyPercent: &cpuLocal, RunningSessions: 1}},
			"build": {Status: &protocol.MachineStatus{CPUBusyPercent: &cpuRemote, RunningSessions: 3}},
		})
		s.Resources.Fleet.Unread.Set([]string{"SleepingBox"})
		s.UsageOpen.Set(true)
	})
	r.Settle()

	// Opening desktop Usage defaults to All computers.
	if got := s.Resources.Fleet.Host.GetUntracked(); got != state.UsageAllHosts {
		t.Fatalf("desktop Usage Fleet.Host on open = %q, want %q", got, state.UsageAllHosts)
	}
	if !r.Exists("text:/All computers/") {
		t.Error("expected Usage dialog heading/selector to show 'All computers'")
	}
	if !r.Exists("id:usage-unread >> text:/SleepingBox/") {
		t.Error("expected unread computers note mentioning SleepingBox")
	}

	// Switch to Resources tab: while showing All computers, desktop renders cluster machines overview.
	r.Press("id:usage-tab-resources")
	r.Settle()
	r.Post(func() {
		s.Resources.Fleet.Machines.Set(map[string]state.HostMachine{
			"":      {Status: &protocol.MachineStatus{CPUBusyPercent: &cpuLocal, RunningSessions: 1}},
			"build": {Status: &protocol.MachineStatus{CPUBusyPercent: &cpuRemote, RunningSessions: 3}},
		})
	})
	r.Settle()
	if !r.Exists("id:usage-machines") {
		t.Fatal("expected cluster machines list on desktop Resources tab when All computers is selected")
	}
	if !r.Exists("id:usage-machine-here >> text:/12%/") {
		t.Error("expected active host machine summary on Resources tab")
	}
	if !r.Exists("id:usage-machine-build >> text:/48%/") {
		t.Error("expected remote host BuildBox machine summary on Resources tab")
	}
	if !r.Exists("id:usage-machine-offline") {
		t.Error("expected offline remote host SleepingBox listed in machines view")
	}

	// Clicking BuildBox drills into BuildBox's resources and groups processes using BuildBox's workspaces/projects.
	r.Press("id:usage-machine-build")
	r.Settle()
	if got := s.Resources.Fleet.Host.GetUntracked(); got != "build" {
		t.Fatalf("after clicking BuildBox, Fleet.Host = %q, want %q", got, "build")
	}
	r.Post(func() {
		s.Resources.Snapshot.Set(&protocol.ResourcesSnapshot{
			Usage: []protocol.ResourceUsage{
				{
					Kind:        protocol.ResourceKindTerminal,
					ID:          "term-remote-1",
					WorkspaceID: "ws-remote",
					Name:        "cargo build",
					Processes:   2,
					MemoryBytes: 64 * 1024 * 1024,
					CPUPercent:  35,
				},
			},
		})
	})
	r.Settle()
	if !r.Exists("id:usage-resources-group-ws-remote >> text:/ClusterRepo/") {
		t.Error("expected remote process grouped under remote host's project 'ClusterRepo'")
	}
	if !r.Exists("id:usage-resource-row-term-remote-1") {
		t.Error("expected remote terminal resource row")
	}

	// Clicking End targets the remote host ("build"), not the active host ("").
	r.Press("id:usage-resource-end-term-remote-1")
	r.Settle()
	if gotHost := s.Resources.EndHost(); gotHost != "build" {
		t.Errorf("EndHost = %q, want %q", gotHost, "build")
	}

	// Closing Usage resets Fleet.Host back to "".
	r.Post(func() { s.UsageOpen.Set(false) })
	r.Settle()
	if got := s.Resources.Fleet.Host.GetUntracked(); got != "" {
		t.Errorf("closed desktop Usage still has Fleet.Host = %q, want empty", got)
	}
}
