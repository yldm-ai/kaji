package main

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone/navigation"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone/shell"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// seedHostMinute gives the computer a minute of readings. One whose daemon is old counts neither the network nor what its disks do.
func seedHostMinute(s *state.AppState, old bool) {
	s.Hosts.Set([]state.HostEntry{{ID: "studio", Name: "Mac Studio", URL: "ws://192.168.1.20:6767/ws"}})
	s.ActiveHostID.Set("studio")
	s.ConnStatus.Set("connected")
	s.ServerInfo.Set(protocol.ServerInfoPayload{ServerID: "server-studio", Version: "0.3.0"})
	for i := range state.NodeHistory {
		f := float64(i)
		cpu, load, total := 32+14*math.Sin(f/5)+6*math.Sin(f*1.7), 2.31+.4*math.Sin(f/9), uint64(36<<30)
		available := uint64(float64(total) * (.29 - .02*math.Sin(f/9)))
		m := &protocol.MachineStatus{Cores: 12, CPUBusyPercent: &cpu, Load1: &load, MemoryTotal: &total, MemoryAvailable: &available,
			Disks: []protocol.DiskStatus{{Role: protocol.DiskRoleHome, Path: "/", Free: 245 << 30, Total: 494 << 30}}}
		if !old {
			m.DiskTraffic = &protocol.Traffic{In: 4.1e6 + 3e6*math.Sin(f/4), Out: 1.9e6 + 1e6*math.Cos(f/3)}
			m.NetworkTraffic = &protocol.Traffic{In: 62e6 + 42e6*math.Sin(f/6) + 9e6*math.Sin(f*1.7), Out: 21e6 + 9e6*math.Cos(f/5)}
		}
		s.Nodes.SetReadingForTest("studio", &protocol.DaemonStatus{Version: "0.3.0", UptimeSec: 172800, Sessions: 4, RunningSessions: 2, Terminals: 1}, m)
	}
}

// TestHostPageTraffic opens a computer's page: the network has a chart under the load and the disk says what is read and written, where the daemon counts them.
func TestHostPageTraffic(t *testing.T) {
	for _, tc := range []struct {
		name, look string
		width      core.Points
		old        bool
	}{{"light", "light", 390, false}, {"dark", "dark", 390, false}, {"narrow", "light", 320, false}, {"old-daemon", "light", 390, true}} {
		t.Run(tc.name, func(t *testing.T) {
			var s *state.AppState
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				s = state.NewAppState(cx, state.BootOptions{SkipFirstRun: true, InitialAppearance: tc.look})
				return shell.Root{Client: client, App: s}
			}, nsgotest.Size(tc.width, 1100), nsgotest.Idiom(core.IdiomPhone), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
			app.Settle()
			app.Post(func() {
				navigation.Of(s.Shell).SelectMobileTab(navigation.MobileTabHosts)
				seedHostMinute(s, tc.old)
			})
			app.WaitFor("id:host-card-studio", 5*time.Second)
			app.Press("id:host-card-studio")
			app.WaitFor("id:host-chart-load", 5*time.Second)
			app.Settle()
			app.Screenshot("host-page/" + tc.name)
			if tc.old {
				if app.Exists("id:host-chart-network") || app.Exists("id:host-disk-traffic") {
					t.Error("the page shows traffic that the daemon does not count")
				}
				return
			}
			if label := app.Find("id:host-chart-network").Props.Label; !strings.Contains(label, "Received") || !strings.Contains(label, "MB/s") {
				t.Errorf("the network's chart says %q", label)
			}
			if !app.Exists("id:host-disk-traffic") {
				t.Error("the page does not say what the disk reads and writes")
			}
		})
	}
}
