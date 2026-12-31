//go:build !js

package screens

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fakehost"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestPlacementChoicesHaveNames reads the limits of a host to a screen reader.
func TestPlacementChoicesHaveNames(t *testing.T) {
	r := fakehost.Start(t, func(h *fakehost.Host) { h.Always(protocol.MsgDaemonConfigGetReq, protocol.DaemonConfig{}) }, daemonPlacementSection)
	s := r.State
	r.WaitUntil(5*time.Second, func() bool { return core.Untracked(s.Scope, s.ConfigKnown) })
	info := s.ServerInfo.GetUntracked()
	info.Features.Placement = true
	s.ServerInfo.Set(info)
	r.WaitFor("id:settings-placement-disk", 3*time.Second)
	names := map[string]string{}
	for _, id := range []string{"sessions", "cpu", "memory", "disk"} {
		name := r.Find("id:settings-placement-" + id).Props.Label
		if name == "" || names[name] != "" {
			t.Errorf("the limit %s is called %q, as is %q", id, name, names[name])
		}
		names[name] = id
	}
	// The choice is made anew when the host has another value, and keeps its name.
	s.DaemonConfig.Update(func(c protocol.DaemonConfig) protocol.DaemonConfig {
		c.Placement.MaxSessions = 7
		return c
	})
	r.Settle()
	if got := r.Find("id:settings-placement-sessions").Props.Label; names[got] != "sessions" {
		t.Errorf("the limit of sessions is called %q after a change", got)
	}
}
