//go:build !js

package server

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/daemon/fleet/placement"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// worker runs until its turn is cut, except when it is told to go on.
type worker struct{ providers.Provider }

func (worker) ID() string { return "worker" }

func (w worker) Snapshot(ctx context.Context) protocol.ProviderSnapshotEntry {
	s := w.Provider.Snapshot(ctx)
	s.Provider, s.DefaultModeID = "worker", protocol.SessionModeFullAccess
	return s
}

func (worker) RunTurn(ctx context.Context, req providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	if strings.Contains(req.Prompt, "the one you worked on was overloaded") || strings.Contains(req.Prompt, "the move did not work") {
		sink.OnAssistantDelta("went on")
		return providers.TurnResult{}, nil
	}
	if err := os.WriteFile(filepath.Join(req.Cwd, "half.txt"), []byte("half done\n"), 0o644); err != nil {
		return providers.TurnResult{}, err
	}
	<-ctx.Done()
	return providers.TurnResult{}, ctx.Err()
}

// strainedHosts has a session at work on the host that then gets overloaded.
func strainedHosts(t *testing.T, ctx context.Context, change ...func(*protocol.CreateWorkspaceRequest)) (here, there *placedHost, a protocol.SessionSnapshot) {
	t.Helper()
	minTurn, hold := relieveMinTurn, balanceHold
	relieveMinTurn, balanceHold = 0, time.Minute
	t.Cleanup(func() { relieveMinTurn, balanceHold = minTurn, hold })
	here, there, _ = newPlacedHosts(t, ctx, 4)
	register := func(h *placedHost) { h.providers().Register(worker{providers.NewMockProvider()}) }
	register(here)
	register(there)
	there.link(t, ctx, "Laptop", here)
	here.cpu.Store(5)
	there.cpu.Store(40)
	here.conn.placer.Refresh(ctx)
	req := here.request("Write the report")
	req.InitialSession.Provider, req.InitialSession.Mode = "worker", protocol.SessionModeFullAccess
	for _, f := range change {
		f(&req)
	}
	resp, err := here.cl.CreateWorkspace(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.Host != nil && resp.Host.ID != "" {
		t.Fatalf("placed on %+v", resp.Host)
	}
	waitFor(t, 20*time.Second, "the half of the work", func() bool {
		for _, s := range here.sessions.List("", false) {
			if _, err := os.Stat(filepath.Join(s.Cwd, "half.txt")); err == nil && s.Status == protocol.SessionStatusRunning {
				a = s
				return true
			}
		}
		return false
	})
	// Lower than its load, which is quicker than waiting for the smoothed reading to rise.
	here.setPlacement(t, ctx, func(c *protocol.PlacementConfig) { c.MaxCPUPercent = 1 })
	register(here) // a new configuration comes with a new registry
	waitFor(t, 20*time.Second, "the first host to be overloaded", func() bool {
		here.conn.placer.Refresh(ctx)
		st := here.conn.placer.Status(ctx)
		return placement.Overloaded(&st.Hosts[0]) && len(here.conn.placer.Order(ctx, protocol.HostRules{})) == 1
	})
	return here, there, a
}

// The brain follows its sessions where it started them.
func TestSessionsOfTheBrainStayOnAnOverloadedHost(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	here, _, a := strainedHosts(t, ctx, func(req *protocol.CreateWorkspaceRequest) {
		req.InitialSession.Labels = map[string]string{protocol.LabelDispatchedBy: protocol.TaskDispatcher{Kind: protocol.TaskByBrain}.Label()}
	})
	if by := protocol.ParseTaskDispatcher(a.Labels[protocol.LabelDispatchedBy]); by.Kind != protocol.TaskByBrain {
		t.Fatalf("given out by %+v", by)
	}
	if ids := here.sessions.Relocatable(0); len(ids) != 0 {
		t.Errorf("these would move: %v", ids)
	}
}

func TestWorkLeavesAnOverloadedHost(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	here, there, a := strainedHosts(t, ctx)

	waited := make(chan protocol.WaitForFinishResponse, 1)
	go func() {
		r, err := here.cl.WaitForFinish(ctx, a.ID, 60000)
		if err != nil {
			r.LastMessage = err.Error()
		}
		waited <- r
	}()
	time.Sleep(200 * time.Millisecond) // until the wait is there

	var strain placement.Strain
	now := time.Now()
	here.balance(ctx, &strain, now)
	if s, _ := here.sessions.Get(a.ID); s.Status != protocol.SessionStatusRunning {
		t.Fatal("a session left at the first sight of load")
	}
	here.balance(ctx, &strain, now.Add(2*time.Minute))
	select {
	case r := <-waited:
		t.Fatalf("the wait ended with the turn: %+v", r)
	default:
	}
	var moved protocol.SessionSnapshot
	waitFor(t, 40*time.Second, "the session to go on there", func() bool {
		s, _ := here.sessions.Get(a.ID)
		_, id, _, ok := protocol.SessionMovedTo(s)
		if !ok {
			return false
		}
		moved, _ = there.sessions.Get(id)
		return moved.LastAssistantText == "went on" && s.Labels[protocol.LabelGoOnThere] == ""
	})
	if b, err := os.ReadFile(filepath.Join(moved.Cwd, "half.txt")); err != nil || string(b) != "half done\n" {
		t.Errorf("the unsaved work = %q, %v", b, err)
	}
	if r := <-waited; r.Session.ID != moved.ID || r.LastMessage != "went on" || r.Canceled {
		t.Errorf("whoever waited for the work got %+v", r)
	}
	if moved.Mode != protocol.SessionModeFullAccess || moved.Labels[protocol.LabelTaskID] != a.Labels[protocol.LabelTaskID] {
		t.Errorf("it goes on as %+v", moved)
	}
	s, _ := here.sessions.Get(a.ID)
	if s.AttentionRequired || s.WaitingOn != nil || s.Labels["resume_on_startup"] != "" {
		t.Errorf("the session left behind = %+v", s)
	}
	if n := len(there.sessions.Relocatable(0)); n != 0 {
		t.Errorf("%d sessions would move again", n)
	}
}

// A cloud node is linked to the control computer only, and is where most of the room is.
func TestWorkLeavesForAHostThatOnlyTheControlComputerReaches(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	minTurn := relieveMinTurn
	relieveMinTurn = 0
	t.Cleanup(func() { relieveMinTurn = minTurn })
	all := startPlacedHosts(t, ctx, 8, "control", "a", "node")
	control, a, b := all[0], all[1], all[2]
	control.link(t, ctx, "Alpha", a)
	if _, err := control.store.SaveConnectedHost(protocol.ConnectedHost{ID: "cloud-1", Name: "Cloud", URL: b.WSURL()}); err != nil {
		t.Fatal(err)
	}
	control.conn.links.Sync()
	for _, h := range []*placedHost{a, b} {
		h.providers().Register(worker{providers.NewMockProvider()})
	}
	waitFor(t, 20*time.Second, "the node to be on the list of the other host", func() bool {
		a.conn.fleet.Exchange()
		h, err := a.entryHost(b.ServerID())
		return err == nil && h.Status == "online" && !a.isControl()
	})
	control.cpu.Store(60)
	a.cpu.Store(5)
	b.cpu.Store(60)
	control.conn.placer.Refresh(ctx)
	req := a.request("Write the report")
	req.InitialSession.Provider, req.InitialSession.Mode = "worker", protocol.SessionModeFullAccess
	if resp, err := a.cl.CreateWorkspace(ctx, req); err != nil || resp.Host != nil && resp.Host.ID != "" {
		t.Fatalf("placed on %+v, %v", resp.Host, err)
	}
	var work protocol.SessionSnapshot
	waitFor(t, 20*time.Second, "the half of the work", func() bool {
		for _, s := range a.sessions.List("", false) {
			if _, err := os.Stat(filepath.Join(s.Cwd, "half.txt")); err == nil && s.Status == protocol.SessionStatusRunning {
				work = s
				return true
			}
		}
		return false
	})
	waited := make(chan protocol.WaitForFinishResponse, 1)
	go func() {
		r, err := a.cl.WaitForFinish(ctx, work.ID, 60000)
		if err != nil {
			r.LastMessage = err.Error()
		}
		waited <- r
	}()
	time.Sleep(200 * time.Millisecond) // until the wait is there

	if h, ok := a.conn.links.Resolve(b.ServerID()); ok {
		t.Fatalf("the host has a link of its own to the node: %+v", h)
	}
	res, err := a.relieve(ctx, []string{b.ServerID()})
	if err != nil || res.SessionID != work.ID || res.ServerID != b.ServerID() {
		t.Fatalf("relieve = %+v, %v", res, err)
	}
	waitFor(t, 40*time.Second, "the session to go on there", func() bool {
		s, _ := a.sessions.Get(work.ID)
		_, id, _, ok := protocol.SessionMovedTo(s)
		if !ok {
			return false
		}
		moved, _ := b.sessions.Get(id)
		return moved.LastAssistantText == "went on" && s.Labels[protocol.LabelGoOnThere] == ""
	})
	if r := <-waited; r.LastMessage != "went on" || r.Canceled {
		t.Errorf("whoever waited for the work got %+v", r)
	}
}

func TestWorkGoesOnHereWhenItCannotLeave(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	here, there, a := strainedHosts(t, ctx)
	// The host is gone by the time the turn is cut.
	there.Close()
	go here.relocate(a.ID, there.ServerID())
	waitFor(t, 40*time.Second, "the session to go on here", func() bool {
		s, _ := here.sessions.Get(a.ID)
		return s.LastAssistantText == "went on" && s.Status == protocol.SessionStatusIdle
	})
	s, _ := here.sessions.Get(a.ID)
	if _, _, _, moved := protocol.SessionMovedTo(s); moved || s.Labels["resume_on_startup"] != "" || s.WaitingOn != nil {
		t.Errorf("the session = %+v", s)
	}
}

func TestOnlyWorkThatMayLeaveIsMoved(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	here, there, a := strainedHosts(t, ctx)
	room := []string{there.ServerID()}
	stays := func(why string) {
		t.Helper()
		res, err := here.relieve(ctx, room)
		if s, _ := here.sessions.Get(a.ID); err != nil || res.SessionID != "" || res.Reason == "" || s.Status != protocol.SessionStatusRunning {
			t.Fatalf("%s: %+v, %v, %s", why, res, err, s.Status)
		}
	}
	here.setPlacement(t, ctx, func(c *protocol.PlacementConfig) { c.KeepSessions = true })
	stays("keep_sessions")
	here.setPlacement(t, ctx, func(c *protocol.PlacementConfig) { c.KeepSessions = false })
	label := func(k, v string) {
		t.Helper()
		if _, err := here.cl.UpdateSession(ctx, protocol.UpdateSessionRequest{SessionID: a.ID, Labels: map[string]string{k: v}}); err != nil {
			t.Fatal(err)
		}
	}
	label("team", "a")
	stays("a label the move would lose")
	label("team", "")
	label(protocol.LabelPlaced, "")
	stays("a host the user chose")
	label(protocol.LabelPlaced, "true")
	relieveMinTurn = time.Hour
	stays("a turn that just began")
	relieveMinTurn = 0
	done := make(chan struct{})
	wctx, stop := context.WithCancel(ctx)
	go func() { defer close(done); _, _ = here.sessions.WaitForFinish(wctx, a.ID) }()
	waitFor(t, 10*time.Second, "somebody to wait for the turn", func() bool { return len(here.sessions.Relocatable(0)) == 0 })
	stays("somebody waits for the turn")
	stop()
	<-done
}
