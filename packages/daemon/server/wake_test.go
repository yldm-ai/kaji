//go:build !js

package server

import (
	"context"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/fleet/placement"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// pausingHost is the way to a daemon that is shut while the file awake is missing, as the gateway of a paused cloud machine is.
type pausingHost struct {
	url, awake, log string

	mu    sync.Mutex
	conns []net.Conn
}

func newPausingHost(t *testing.T, to *placedHost) *pausingHost {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	dir := t.TempDir()
	p := &pausingHost{url: "ws://" + l.Addr().String() + "/ws", awake: filepath.Join(dir, "awake"), log: filepath.Join(dir, "log")}
	if err := os.WriteFile(p.awake, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	target := strings.TrimSuffix(strings.TrimPrefix(to.WSURL(), "ws://"), "/ws")
	go func() {
		for {
			in, err := l.Accept()
			if err != nil {
				return
			}
			if _, err := os.Stat(p.awake); err != nil {
				in.Close()
				continue
			}
			out, err := net.Dial("tcp", target)
			if err != nil {
				in.Close()
				continue
			}
			p.mu.Lock()
			p.conns = append(p.conns, in, out)
			p.mu.Unlock()
			go func() { _, _ = io.Copy(out, in); out.Close() }()
			go func() { _, _ = io.Copy(in, out); in.Close() }()
		}
	}()
	return p
}

func (p *pausingHost) pause(t *testing.T) {
	t.Helper()
	if err := os.Remove(p.awake); err != nil {
		t.Fatal(err)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, c := range p.conns {
		c.Close()
	}
	p.conns = nil
}

// woken is how often the wake command ran.
func (p *pausingHost) woken() int {
	b, _ := os.ReadFile(p.log)
	return strings.Count(string(b), "x")
}

// newPausedHost returns a daemon that takes no placed work itself, and one it is linked to that is paused. command wakes that, where $AWAKE and $LOG stand for its files.
func newPausedHost(t *testing.T, ctx context.Context, command string) (here, there *placedHost, p *pausingHost, link string) {
	t.Helper()
	all := startPlacedHosts(t, ctx, 4, "here", "there")
	here, there = all[0], all[1]
	p = newPausingHost(t, there)
	host, err := here.cl.AddHubHost(ctx, protocol.ConnectedHost{Name: "Paused Box", URL: p.url})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, 10*time.Second, "host link online", func() bool {
		_, _, err := here.conn.links.Client(host.ID)
		return err == nil
	})
	command = strings.NewReplacer("$AWAKE", p.awake, "$LOG", p.log).Replace(command)
	if _, err := here.cfgMgr.UpdateConfig(func(c *protocol.DaemonConfig) { c.WakeHosts = map[string]string{"paused box": command} }); err != nil {
		t.Fatal(err)
	}
	here.setPlacement(t, ctx, func(c *protocol.PlacementConfig) { c.Disabled = true })
	// What the host told of itself before it paused counts while it is away.
	waitFor(t, 10*time.Second, "load of the host", func() bool {
		here.conn.placer.Refresh(ctx)
		for _, h := range here.conn.placer.Status(ctx).Hosts {
			if h.ID == host.ID {
				return h.Load != nil
			}
		}
		return false
	})
	p.pause(t)
	waitFor(t, 20*time.Second, "host paused", func() bool {
		here.conn.placer.Refresh(ctx)
		for _, h := range here.conn.placer.Status(ctx).Hosts {
			if h.ID == host.ID {
				return h.Reason == protocol.PlacementOffline
			}
		}
		return false
	})
	return here, there, p, host.ID
}

const wakes = `echo x >> "$LOG"; touch "$AWAKE"`

func TestWaitingWorkWakesAPausedHost(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	here, there, p, link := newPausedHost(t, ctx, wakes)
	// Neither the readings of the hosts nor the attempts to connect wake it.
	time.Sleep(4 * time.Second)
	here.conn.placer.Refresh(ctx)
	if n := p.woken(); n != 0 {
		t.Fatalf("an idle paused host was woken %d times", n)
	}
	res, err := here.cl.CreateWorkspace(ctx, here.request("Say hello"))
	if err != nil {
		t.Fatal(err)
	}
	if res.Host == nil || res.Host.ID != link || res.Host.ServerID != there.cfgMgr.ServerID() {
		t.Fatalf("the work went to %+v, not to the host that was woken", res.Host)
	}
	if n := p.woken(); n != 1 {
		t.Fatalf("one piece of work woke the host %d times", n)
	}
}

func TestWorkThatAHostMayNotTakeLeavesItPaused(t *testing.T) {
	was := placementWait
	placementWait = time.Second
	t.Cleanup(func() { placementWait = was })
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	here, _, p, _ := newPausedHost(t, ctx, wakes)
	for _, rules := range []protocol.HostRules{
		{NodeSelector: map[string]string{"gpu": "yes"}},
		{NodeSelector: map[string]string{protocol.HostLabelHost: "kaji-other"}},
	} {
		req := here.request("Say hello")
		req.Placement.HostRules = rules
		if res, err := here.cl.CreateWorkspace(ctx, req); err == nil {
			t.Fatalf("work for %v went to %+v", rules, res.Host)
		}
	}
	if n := p.woken(); n != 0 {
		t.Fatalf("work that the host may not take woke it %d times", n)
	}
}

// decidesConstraint is an advisor that is sure of a constraint and says nothing else.
type decidesConstraint placement.TaskConstraint

func (c decidesConstraint) DecidePlacement(context.Context, placement.PlacementInput) (placement.PlacementClientResult, error) {
	return placement.PlacementClientResult{Constraint: placement.PlacementChoice{Present: true, Choice: string(c), Confidence: 0.99}}, nil
}

func TestWorkWithAConstraintThatAPausedHostFailsLeavesItPaused(t *testing.T) {
	was := placementWait
	placementWait = time.Second
	t.Cleanup(func() { placementWait = was })
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	here, _, p, link := newPausedHost(t, ctx, wakes)
	here.tiers = placement.NewTierClassifier(placement.TierClassifierOptions{PlacementDecider: decidesConstraint(placement.TaskConstraintWindows)})
	if res, err := here.cl.CreateWorkspace(ctx, here.request("Say hello")); err == nil {
		t.Fatalf("work for Windows went to %+v", res.Host)
	}
	if n := p.woken(); n != 0 {
		t.Fatalf("work that needs Windows woke the host %d times", n)
	}
	// The same host is woken for work whose constraint it meets, also when that forbids a cloud node.
	here.tiers = placement.NewTierClassifier(placement.TierClassifierOptions{PlacementDecider: decidesConstraint(placement.TaskConstraintGiteaIntranet)})
	res, err := here.cl.CreateWorkspace(ctx, here.request("Say hello"))
	if err != nil {
		t.Fatal(err)
	}
	if n := p.woken(); n != 1 || res.Host == nil || res.Host.ID != link {
		t.Fatalf("work that the host can do woke it %d times and went to %+v", n, res.Host)
	}
}

func TestAHostThatCannotBeWokenSaysWhy(t *testing.T) {
	was := placementWait
	placementWait = 5 * time.Second
	t.Cleanup(func() { placementWait = was })
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	here, _, p, _ := newPausedHost(t, ctx, `echo x >> "$LOG"; echo "machine_cooldown: 300 seconds left" >&2; exit 1`)
	_, err := here.cl.CreateWorkspace(ctx, here.request("Say hello"))
	if err == nil || !strings.Contains(err.Error(), "Paused Box could not be woken") || !strings.Contains(err.Error(), "machine_cooldown: 300 seconds left") {
		t.Fatalf("the work failed with %v", err)
	}
	if n := p.woken(); n != 1 {
		t.Fatalf("a refused wake was tried %d times within %s", n, wakeRetry)
	}
}

func TestOnlyWorkWakesAHostThatIsNamed(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	here, there, p, link := newPausedHost(t, ctx, wakes)
	hosts := mcpRemoteHosts{d: here.Daemon}
	if err := hosts.Call(ctx, link, protocol.MsgFetchSessionsReq, nil, nil); err == nil {
		t.Fatal("a paused host answered")
	}
	if n := p.woken(); n != 0 {
		t.Fatalf("looking at a paused host woke it %d times", n)
	}
	var res protocol.CreateWorkspaceResponse
	req := protocol.CreateWorkspaceRequest{ProjectID: there.project.ID, Cwd: there.repo, InitialSession: &protocol.SessionConfig{Provider: "demo", Mode: "default"}, InitialPrompt: "Say hello"}
	if err := hosts.Call(ctx, link, protocol.MsgCreateWorkspaceReq, req, &res); err != nil {
		t.Fatal(err)
	}
	if n := p.woken(); n != 1 || res.Workspace.ID == "" {
		t.Fatalf("work for the host woke it %d times and made workspace %q", n, res.Workspace.ID)
	}
}
