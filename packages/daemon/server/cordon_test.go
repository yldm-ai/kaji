//go:build !js

package server

import (
	"context"
	"strings"
	"testing"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func newCordonedHosts(t *testing.T, ctx context.Context) (control, a *placedHost) {
	t.Helper()
	control, a, _ = newPlacedHosts(t, ctx, 8)
	control.setPlacement(t, ctx, func(c *protocol.PlacementConfig) { c.ControlWork = false })
	control.conn.placer.Refresh(ctx)
	return control, a
}

func TestTheControlComputerTakesNoWorkByItself(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	control, a := newCordonedHosts(t, ctx)
	// It would win by its load.
	control.cpu.Store(1)
	a.cpu.Store(60)
	control.conn.placer.Refresh(ctx)

	resp, err := control.cl.CreateWorkspace(ctx, control.request("Hello"))
	if err != nil {
		t.Fatal(err)
	}
	if resp.Host == nil || resp.Host.ServerID != a.ServerID() || !strings.Contains(resp.PlacedBecause, "is the control computer") {
		t.Errorf("placed on %+v because %q", resp.Host, resp.PlacedBecause)
	}

	req := control.request("Hello")
	req.Placement.Tolerations = []string{protocol.ControlTaint}
	resp, err = control.cl.CreateWorkspace(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.Host != nil || resp.Session == nil || !protocol.SessionTolerates(resp.Session.Labels, protocol.ControlTaint) {
		t.Errorf("work that tolerates the control computer went to %+v as %+v", resp.Host, resp.Session)
	}

	// The other host is full: the work must not fall back to the control computer.
	a.setPlacement(t, ctx, func(c *protocol.PlacementConfig) { c.Disabled = true })
	control.conn.placer.Refresh(ctx)
	if resp, err := control.cl.CreateWorkspace(ctx, control.request("Hello")); err == nil {
		t.Errorf("placed on %+v because %q, want an error", resp.Host, resp.PlacedBecause)
	}

	st := control.ownPlacementStatus(ctx)
	if why := whyNoWork(&st.Hosts[0]); !strings.Contains(why, "is the control computer") {
		t.Errorf("the digest says %q", why)
	}
	used, load1, cores := 97.0, 175.0, 20
	hot := protocol.PlacementHost{Reason: protocol.PlacementTaint, Load: &protocol.HostLoad{Cores: cores, Load1: &load1, MemoryPercent: &used, Reason: protocol.PlacementMemory, Held: 12, Caps: protocol.PlacementConfig{MaxMemoryPercent: 85, Taints: []string{protocol.ControlTaint}}}}
	if why, want := whyNoWork(&hot), "is the control computer, which only takes work that tolerates control; memory is 97% used and its cap is 85%; its load average is 175 on 20 cores; 12 sessions wait to go on"; why != want {
		t.Errorf("the digest says %q, want %q", why, want)
	}
	control.setPlacement(t, ctx, func(c *protocol.PlacementConfig) { c.ControlWork = true })
	if l := control.hostLoad(ctx); len(l.Caps.Taints) != 0 {
		t.Errorf("taints %v although it takes work", l.Caps.Taints)
	}
}

func TestSubagentsOnTheControlComputerNeedItsName(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	control, _ := newCordonedHosts(t, ctx)
	create := func(serverID string) string {
		t.Helper()
		st, ct := sdkmcp.NewInMemoryTransports()
		if _, err := control.mcp.SessionServer("").Connect(ctx, st, nil); err != nil {
			t.Fatal(err)
		}
		cs, err := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, ct, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer cs.Close()
		res, err := cs.CallTool(ctx, &sdkmcp.CallToolParams{Name: "create_session", Arguments: map[string]any{"cwd": control.repo, "provider": "demo", "prompt": "Hello", "server_id": serverID}})
		if err != nil {
			t.Fatal(err)
		}
		if text := res.Content[0].(*sdkmcp.TextContent).Text; res.IsError {
			return text
		}
		return ""
	}
	if why := create(""); !strings.Contains(why, "control computer") {
		t.Errorf("a session without a host: %q", why)
	}
	if why := create(control.ServerID()); why != "" {
		t.Errorf("a session for this host: %s", why)
	}
}

func TestAdmissionOfSessionsThatGoOn(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	control, a := newCordonedHosts(t, ctx)
	plain := protocol.SessionSnapshot{ID: "s"}
	if why := control.admitSession(plain, false); !strings.Contains(why, "control computer") {
		t.Errorf("a session on the control computer: %q", why)
	}
	if why := control.admitSession(plain, true); why != "" {
		t.Errorf("a person's prompt there: %q", why)
	}
	tolerant := protocol.SessionSnapshot{ID: "t", Labels: protocol.WithTolerations(nil, protocol.ControlTaint)}
	if why := control.admitSession(tolerant, false); why != "" {
		t.Errorf("a session that tolerates it: %q", why)
	}

	a.cpu.Store(10)
	// 175 processes on 20 cores is about 70 on 8.
	a.load1.Store(70)
	if why := a.admitSession(plain, true); !strings.Contains(why, "load average is 70 on 8 cores") {
		t.Errorf("a session on an overloaded host: %q", why)
	}
	a.load1.Store(1)
	// The sessions that go on at the same moment share the room.
	admitted := 0
	for range 20 {
		if a.admitSession(plain, false) == "" {
			admitted++
		}
	}
	if admitted == 0 || admitted > 8 {
		t.Errorf("%d sessions went on at once, want at most the cap of 8", admitted)
	}
}
