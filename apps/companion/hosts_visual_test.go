package main

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone/navigation"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone/shell"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func seedOverloadedHosts(s *state.AppState) {
	cpuHigh, loadHigh := 92.0, 7.4
	memTotal, memAvail := uint64(32<<30), uint64(3<<30)
	cpuMid, loadMid := 48.0, 3.1
	memAvailBuild := uint64(2 << 30)
	s.Hosts.Set([]state.HostEntry{
		{ID: "studio", Name: "Mac Studio", URL: "ws://192.168.1.20:6767/ws"},
	})
	s.ActiveHostID.Set("studio")
	s.ConnStatus.Set("connected")
	s.ServerInfo.Set(protocol.ServerInfoPayload{
		ServerID: "server-studio",
		Version:  "0.12.0",
		Features: protocol.ServerFeatures{Placement: true},
	})
	s.HubHosts.Set([]protocol.ConnectedHost{
		{ID: "build", Name: "Build Server", ServerID: "server-build", Status: "online", Version: "0.12.0"},
		{ID: "laptop", Name: "Old Laptop", ServerID: "server-laptop", Status: "offline", Version: "0.12.0"},
	})
	s.Nodes.SetReadingForTest("studio",
		&protocol.DaemonStatus{Version: "0.12.0", UptimeSec: 172800, Sessions: 4, RunningSessions: 2, Terminals: 1},
		&protocol.MachineStatus{
			Cores:           12,
			CPUBusyPercent:  &cpuHigh,
			Load1:           &loadHigh,
			MemoryTotal:     &memTotal,
			MemoryAvailable: &memAvail,
			Disks:           []protocol.DiskStatus{{Role: protocol.DiskRoleHome, Path: "/", Free: 240 << 30, Total: 1000 << 30}},
		},
	)
	s.Nodes.SetReadingForTest("build",
		&protocol.DaemonStatus{Version: "0.12.0", UptimeSec: 86400, Sessions: 2, RunningSessions: 1, Terminals: 0},
		&protocol.MachineStatus{
			Cores:           8,
			CPUBusyPercent:  &cpuMid,
			Load1:           &loadMid,
			MemoryTotal:     &memTotal,
			MemoryAvailable: &memAvailBuild,
			Disks:           []protocol.DiskStatus{{Role: protocol.DiskRoleHome, Path: "/", Free: 2 << 30, Total: 500 << 30}},
		},
	)
	s.Nodes.SetPlacementForTest(
		protocol.PlacementHost{
			ServerID: "server-build",
			Name:     "Build Server",
			Reason:   protocol.PlacementTaint,
			Load: &protocol.HostLoad{
				Caps: protocol.PlacementConfig{
					MaxCPUPercent:    85,
					MaxMemoryPercent: 85,
					MinFreeDiskGB:    5,
					MaxSessions:      8,
					Taints:           []string{"ci", "gpu=true"},
				},
			},
		},
	)
	s.Resources.Pressure.Set(&protocol.HostPressure{
		Kind:     protocol.PressureCPU,
		Severity: protocol.PressureWarning,
		Since:    time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC),
		Heaviest: []protocol.ResourceUsage{
			{Kind: protocol.ResourceKindSession, ID: "s1", Name: "Refactor auth flow", CPUPercent: 185, MemoryBytes: 4 << 30},
			{Kind: protocol.ResourceKindTerminal, ID: "t1", Name: "go test ./...", CPUPercent: 142, MemoryBytes: 2 << 30},
		},
	})
}

func TestPhoneHostsQuietRedesign(t *testing.T) {
	var s *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{
			SkipFirstRun:      true,
			InitialAppearance: "dark",
		})
		return shell.Root{Client: client, App: s}
	},
		nsgotest.Size(390, 844),
		nsgotest.Idiom(core.IdiomPhone),
		nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}),
	)
	app.Settle()
	app.Post(func() {
		navigation.Of(s.Shell).SelectMobileTab(navigation.MobileTabHosts)
	})
	app.Settle()
	app.Post(func() {
		seedOverloadedHosts(s)
	})
	app.WaitFor("id:host-alert-studio", 5*time.Second)
	// Warm up paint frame on web targets before capturing the first screenshot.
	app.Press("id:tab-hosts")
	app.Settle()

	if app.Exists("id:host-pressure-notice") {
		t.Fatal("noisy top pressure banner should not appear on Hosts tab")
	}
	if !app.Exists("id:host-alert-studio >> text:High CPU") || !app.Exists("id:host-alert-build >> text:Low disk space") {
		t.Fatalf("expected quiet per-host status lines, got %v", app.Texts())
	}
	app.Screenshot("after/hosts-dark")

	// Open the Liquid Glass options sheet and verify plain action labels.
	app.Press("id:host-alert-menu-studio")
	app.WaitFor("id:host-alert-sheet", 3*time.Second)
	app.Advance(350 * time.Millisecond)
	app.Settle()
	app.Screenshot("after/hosts-dropdown-dark")

	// Close the sheet without dismissing, then test light mode with both quiet status lines visible.
	app.Back()
	app.WaitForGone("id:host-alert-sheet", 3*time.Second)
	app.Post(func() {
		_ = s.AppearancePref.Set("light")
	})
	app.Settle()
	app.Screenshot("after/hosts-light")

	// Switch back to dark, tap direct close on Mac Studio, and confirm it stays dismissed across a fresh pressure event.
	app.Post(func() {
		_ = s.AppearancePref.Set("dark")
	})
	app.Settle()
	app.Press("id:host-alert-close-studio")
	app.WaitForGone("id:host-alert-studio", 3*time.Second)
	app.Post(func() {
		s.Resources.Pressure.Set(&protocol.HostPressure{
			Kind:     protocol.PressureMemory,
			Severity: protocol.PressureSevere,
			Since:    time.Date(2026, 12, 30, 10, 5, 0, 0, time.UTC),
		})
	})
	app.Settle()
	if app.Exists("id:host-alert-studio") {
		t.Fatal("dismissed warning popped back up after new pressure sample")
	}
	app.Screenshot("after/hosts-dismissed-dark")
}
