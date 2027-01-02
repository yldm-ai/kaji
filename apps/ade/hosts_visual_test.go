package main

import (
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/desktop"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// seedHosts gives the app a busy computer, one that is at its limits, and one whose daemon is too old to count the disk and the network, each with a minute of readings.
func seedHosts(s *state.AppState) {
	s.Hosts.Set([]state.HostEntry{{ID: "studio", Name: "Mac Studio", URL: "ws://192.168.1.20:6767/ws"}})
	s.ActiveHostID.Set("studio")
	s.ConnStatus.Set("connected")
	s.ServerInfo.Set(protocol.ServerInfoPayload{ServerID: "server-studio", Version: "0.3.0"})
	s.HubHosts.Set([]protocol.ConnectedHost{
		{ID: "build", Name: "Build Server", ServerID: "server-build", Status: "online", Version: "0.3.0"},
		{ID: "laptop", Name: "Old Laptop", ServerID: "server-laptop", Status: "online", Version: "0.2.4"},
	})
	workers := 3
	for i := range state.NodeHistory {
		f := float64(i)
		read := func(id string, cores int, cpu, load, memory float64, total uint64, diskFree, diskTotal uint64, old bool) {
			system, load5, load15 := cpu*.3, load*.86, load*.75
			available, swap := uint64(float64(total)*(1-memory/100)), total/28
			m := &protocol.MachineStatus{Cores: cores, CPUBusyPercent: &cpu, Load1: &load, MemoryTotal: &total, MemoryAvailable: &available,
				Disks: []protocol.DiskStatus{{Role: protocol.DiskRoleHome, Path: "/", Free: diskFree, Total: diskTotal}}}
			if !old {
				m.CPUSystemPercent, m.Load5, m.Load15, m.SwapUsed = &system, &load5, &load15, &swap
				m.DiskTraffic = &protocol.Traffic{In: 4.1e6 + 3e6*math.Sin(f/4), Out: 1.9e6 + 1e6*math.Cos(f/3)}
				m.NetworkTraffic = &protocol.Traffic{In: 620e3 + 420e3*math.Sin(f/6) + 90e3*math.Sin(f*1.7), Out: 210e3 + 90e3*math.Cos(f/5)}
			}
			s.Nodes.SetReadingForTest(id, &protocol.DaemonStatus{Version: "0.3.0", UptimeSec: 172800, Sessions: 4, RunningSessions: 2, Terminals: 1, Workers: &workers}, m)
		}
		read("studio", 12, 32+14*math.Sin(f/5)+6*math.Sin(f*1.7), 2.31, 71+2*math.Sin(f/9), 36<<30, 245<<30, 494<<30, false)
		read("build", 24, 94+4*math.Sin(f*1.3), 786.35, 88+2*math.Sin(f/7), 64<<30, 3<<30, 512<<30, false)
		read("laptop", 8, 18+9*math.Sin(f/4), .84, 54+3*math.Sin(f/8), 16<<30, 96<<30, 256<<30, true)
	}
}

// TestHostCards shows the cards of Settings > Hosts with sample computers.
func TestHostCards(t *testing.T) {
	var s *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{SkipFirstRun: true, InitialAppearance: "light"})
		return desktop.Root{Client: desktop.ADE, App: s}
	}, nsgotest.Size(1180, 1000), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.WaitFor("id:nav-settings", 10*time.Second)
	app.Press("id:nav-settings")
	app.WaitFor("id:settings-nav-hosts", 10*time.Second)
	app.Press("id:settings-nav-hosts")
	app.WaitFor("id:settings-nodes", 10*time.Second)
	for _, look := range []string{"light", "dark"} {
		app.Post(func() { _ = s.AppearancePref.Set(look) })
		// The app goes on dialing this computer, and each attempt that fails takes the samples with it.
		app.WaitUntil(20*time.Second, func() bool {
			app.Post(func() { seedHosts(s) })
			app.Settle()
			return app.Exists("id:settings-node-build-cpu-value")
		})
		app.Screenshot("hosts/" + look)
	}
}
