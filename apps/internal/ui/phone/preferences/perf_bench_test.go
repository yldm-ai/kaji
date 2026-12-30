//go:build !js

package preferences

import (
	"fmt"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/hostview"
	"github.com/yldm-ai/kaji/apps/internal/ui/screens/settingsdata"
)

// BenchmarkHostsScreenUpdate40 measures reactive updates of the paired computers host list with 40 hosts (including duplicate host names).
func BenchmarkHostsScreenUpdate40(b *testing.B) {
	now := time.Now()
	hosts := make([]state.HostEntry, 40)
	remotes := make(map[string]state.RemoteHost, 40)
	for i := range hosts {
		id := fmt.Sprintf("host-%02d", i)
		hosts[i] = state.HostEntry{
			ID:        id,
			Name:      fmt.Sprintf("Studio Mac %02d", i/2), // intentional duplicate names to exercise disambiguation
			URL:       fmt.Sprintf("ws://10.0.0.%d:6767/ws", i+1),
			Transport: state.HostTransportSSH,
			SSHTarget: fmt.Sprintf("dev@host-%02d.local", i),
		}
		st := state.RemoteOnline
		if i%3 == 0 {
			st = state.RemoteOffline
		}
		remotes[id] = state.RemoteHost{ID: id, Name: hosts[i].Name, Status: st, Lost: now.Add(-time.Duration(i+1) * time.Minute)}
	}
	var s *state.AppState
	app := nsgotest.Start(b, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.Hosts.Set(hosts)
		s.ActiveHostID.Set("host-00")
		s.RemoteSessions.Set(remotes)
		return SettingsComputers(cx, s)
	}, nsgotest.Size(420, 900), nsgotest.Idiom(core.IdiomPhone), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.Settle()

	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		next := make(map[string]state.RemoteHost, len(remotes))
		for k, v := range remotes {
			next[k] = v
		}
		id := fmt.Sprintf("host-%02d", (i%39)+1)
		h := next[id]
		if h.Status == state.RemoteOnline {
			h.Status = state.RemoteOffline
		} else {
			h.Status = state.RemoteOnline
		}
		next[id] = h
		app.Post(func() { s.RemoteSessions.Set(next) })
		app.Settle()
	}
}

// TestPass6HostAddressParity compares the address the list shows for computers of one name with the one every other view of them shows.
func TestPass6HostAddressParity(t *testing.T) {
	hosts := []state.HostEntry{
		{ID: "h1", Name: "Studio", URL: "ws://10.0.0.1:6767/ws", Transport: state.HostTransportSSH, SSHTarget: "dev@a.local"},
		{ID: "h2", Name: "Studio", URL: "ws://10.0.0.2:6767/ws", Transport: state.HostTransportSSH, SSHTarget: "dev@b.local"},
		{ID: "h3", Name: "Unique", URL: "ws://10.0.0.3:6767/ws"},
	}
	var s *state.AppState
	var idx *settingsdata.HostListIndex
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.Hosts.Set(hosts)
		idx = settingsdata.NewHostListIndex(cx, s)
		return core.View{}
	}, nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.Settle()

	app.Post(func() {
		dups := idx.DupNames.Get()
		for _, h := range hosts {
			var got string
			if _, ok := dups[hostview.Name(s.Scope, h)]; ok {
				got = SettingsHostAddressFrom(h)
			}
			want := hostview.Address(s, h)
			if got != want {
				t.Errorf("host %s: fast address = %q, want %q", h.ID, got, want)
			}
		}
	})
	app.Settle()
}
