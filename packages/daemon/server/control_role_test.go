//go:build !js

package server

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/fleet/hub"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// newControlledHosts starts three hosts, of which the first is the control computer.
func newControlledHosts(t *testing.T, ctx context.Context) (control, a, b *placedHost) {
	t.Helper()
	all := startPlacedHosts(t, ctx, 8, "control", "a", "b")
	control, a, b = all[0], all[1], all[2]
	control.link(t, ctx, "Alpha", a)
	control.link(t, ctx, "Beta", b)
	waitFor(t, 20*time.Second, "the others to follow the control computer", func() bool {
		for _, h := range all[1:] {
			if _, _, err := h.controlLink(); h.isControl() || err != nil {
				return false
			}
			if list, err := h.listHosts(); err != nil || len(list) != 2 || list[0].Status != "online" || list[1].Status != "online" {
				return false
			}
		}
		return control.isControl()
	})
	return control, a, b
}

func TestTheControlComputerPlacesTheWorkOfTheOthers(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	control, a, b := newControlledHosts(t, ctx)
	control.cpu.Store(40)
	a.cpu.Store(50)
	b.cpu.Store(5)
	for name, h := range map[string]*placedHost{"control": control, "a": a, "b": b} {
		h.setPlacement(t, ctx, func(c *protocol.PlacementConfig) { c.Labels = map[string]string{"host": name} })
	}
	control.conn.placer.Refresh(ctx)
	// place asks a for work, which only the host with the label may do unless that is "".
	place := func(key, label string) protocol.CreateWorkspaceResponse {
		t.Helper()
		req := a.request("Hello")
		req.IdempotencyKey = key
		if label != "" {
			req.Placement.NodeSelector = map[string]string{"host": label}
		}
		resp, err := a.cl.CreateWorkspace(ctx, req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	count := func(h *placedHost) int {
		t.Helper()
		list, err := h.store.ListWorkspaces(true)
		if err != nil {
			t.Fatal(err)
		}
		return len(list)
	}

	// On a third host, which the one that was asked has no link to.
	first := place("to-b", "")
	if h := first.Host; h == nil || h.ServerID != b.ServerID() || h.ID != a.hostIDOf(b.ServerID()) || !strings.HasPrefix(first.PlacedBecause, "Beta at ") {
		t.Fatalf("placed on %+v because %q, want Beta", first.Host, first.PlacedBecause)
	}
	if ws, ok, _ := b.store.GetWorkspace(first.Workspace.ID); !ok || ws.ProjectID != b.project.ID {
		t.Errorf("Beta has %+v", ws)
	}
	// On the control computer itself.
	if resp := place("to-control", "control"); resp.Host == nil || resp.Host.ServerID != control.ServerID() || resp.Host.ID != a.hostIDOf(control.ServerID()) || resp.PlacedBecause == "" || count(control) != 1 {
		t.Errorf("placed on %+v because %q, want the control computer", resp.Host, resp.PlacedBecause)
	}
	// Where it was asked for.
	resp := place("to-a", "a")
	if ws, ok, _ := a.store.GetWorkspace(resp.Workspace.ID); resp.Host != nil || !ok || ws.ProjectID != a.project.ID || resp.PlacedBecause == "" {
		t.Errorf("placed on %+v because %q, want the host that was asked", resp.Host, resp.PlacedBecause)
	}
	if l := a.hostLoad(ctx); l.Reserved != 0 {
		t.Errorf("%d reservations are left", l.Reserved)
	}
	// Asked again, the work is where it was.
	if again := place("to-b", ""); again.Workspace.ID != first.Workspace.ID || again.Host == nil || again.Host.ServerID != b.ServerID() {
		t.Errorf("a retry made %q on %+v", again.Workspace.ID, again.Host)
	}
	if again := place("to-a", "a"); again.Workspace.ID != resp.Workspace.ID || again.Host != nil {
		t.Errorf("a retry made %q on %+v", again.Workspace.ID, again.Host)
	}
	if x, y, z := count(control), count(a), count(b); x != 1 || y != 1 || z != 1 {
		t.Errorf("%d, %d and %d workspaces, want one on each", x, y, z)
	}

	st, err := a.cl.PlacementStatus(ctx)
	if err != nil || len(st.Hosts) != 3 || st.Hosts[0].ID != "" || st.Hosts[0].ServerID != a.ServerID() || st.Control == nil || st.Control.ServerID != control.ServerID() || !st.Control.Online || st.Last == nil {
		t.Errorf("status %+v, %v", st, err)
	}
	if fleet, err := a.fleetStatus(ctx); err != nil || len(fleet.Nodes) != 3 || fleet.Nodes[0].ID != "" || fleet.Nodes[0].ServerID != a.ServerID() || fleet.Nodes[0].Control || !slices.ContainsFunc(fleet.Nodes, func(n protocol.FleetNode) bool { return n.Control && n.ServerID == control.ServerID() }) {
		t.Errorf("fleet %+v, %v", fleet, err)
	}
	// Only the control computer looks at the others.
	if got := a.conn.placer.Status(ctx); len(got.Hosts) != 1 {
		t.Errorf("a worker follows %d hosts", len(got.Hosts))
	}
}

// Whoever asked follows the work from the daemon that was asked, so it goes to no host which that one cannot reach.
func TestWorkStaysWhereTheAskingComputerCanFollow(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	control, a, b := newControlledHosts(t, ctx)
	b.setPlacement(t, ctx, func(c *protocol.PlacementConfig) { c.Labels = map[string]string{"host": "b"} })
	control.conn.placer.Refresh(ctx)
	ask := protocol.PlacementPlaceRequest{ServerID: a.ServerID(), Workspace: a.request("Hello"), Pushed: true, Want: protocol.HostReserveRequest{Provider: "demo"}}
	if !a.describeMove(ctx, &ask.Workspace, &ask.Want) {
		t.Fatal("the work cannot move")
	}
	ask.Workspace.IdempotencyKey = "anywhere"
	if res, err := control.placeFor(ctx, nil, ask); err != nil || res.Host == nil || res.Host.ServerID == b.ServerID() {
		t.Errorf("placed on %+v, %v", res.Host, err)
	}
	ask.Workspace.IdempotencyKey, ask.Want.HostRules.NodeSelector = "only-b", map[string]string{"host": "b"}
	if _, err := control.placeFor(ctx, nil, ask); err == nil || !strings.Contains(err.Error(), "cannot reach it") {
		t.Errorf("work for a host that the asking computer cannot reach: %v", err)
	}
	ask.Workspace.IdempotencyKey, ask.Hosts = "known-b", []string{b.ServerID()}
	if res, err := control.placeFor(ctx, nil, ask); err != nil || res.Host == nil || res.Host.ServerID != b.ServerID() {
		t.Errorf("placed on %+v, %v; want b", res.Host, err)
	}
}

// While no host has room, a workspace waits at the control computer, but only as long as somebody waits for it. Only a run, which has a session, belongs to the daemon.
func TestWaitingWorkEndsWithWhoAskedForIt(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	control, a, b := newControlledHosts(t, ctx)
	all := []*placedHost{control, a, b}
	for _, h := range all {
		h.cpu.Store(95)
	}
	control.conn.placer.Refresh(ctx)
	waiting := func() (n int) {
		control.conn.asks.mu.Lock()
		defer control.conn.asks.mu.Unlock()
		return len(control.conn.asks.ends)
	}
	ask := func(ctx context.Context, key string) chan error {
		req, done := a.request("Hello"), make(chan error, 1)
		req.IdempotencyKey, req.InitialSession = key, nil
		go func() { _, err := a.placeWorkspace(ctx, nil, req); done <- err }()
		waitFor(t, 20*time.Second, key+" to wait", func() bool { return waiting() == 1 })
		return done
	}
	gone, leave := context.WithCancel(ctx)
	left := ask(gone, "left")
	leave()
	if err := <-left; err == nil {
		t.Fatal("work was started without room for it")
	}
	waitFor(t, 5*time.Second, "the control computer to stop waiting", func() bool { return waiting() == 0 })

	stayed := ask(ctx, "stayed")
	for _, h := range all {
		h.cpu.Store(5)
	}
	if err := <-stayed; err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, h := range all {
		list, err := h.store.ListWorkspaces(true)
		if err != nil {
			t.Fatal(err)
		}
		count += len(list)
	}
	if count != 1 {
		t.Errorf("%d workspaces were made, want the one that somebody waited for", count)
	}
}

// Work that a worker was asked for, and that waits at the control computer, outlives its client and the daemon of the worker.
func TestQueuedWorkOfAWorkerOutlivesItsClient(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	control, a, b := newControlledHosts(t, ctx)
	for _, h := range []*placedHost{control, a, b} {
		h.cpu.Store(95)
	}
	control.conn.placer.Refresh(ctx)
	var log placementLog
	caller := dialTestClient(t, ctx, client.Options{URL: a.WSURL(), ClientType: protocol.ClientCLI}, log.handlers())
	req := a.request("Hello")
	req.Subscribe = true
	gone := make(chan error, 1)
	go func() {
		_, err := caller.CreateWorkspace(ctx, req)
		gone <- err
	}()
	waitFor(t, 20*time.Second, "the work to wait", func() bool { return log.has("Queued for up to") })
	_ = caller.Close()
	<-gone
	records, err := a.store.OwnTaskRecords(a.ServerID())
	if err != nil || len(records) != 1 || records[0].Status != protocol.TaskQueued || !log.has(records[0].ID) {
		t.Fatalf("records %+v, %v; said %q", records, err, log.said)
	}
	a.Close()
	a.restart(t)
	b.cpu.Store(5)
	waitTask(t, a.Daemon, records[0].ID, "the session on the host with room", func(r protocol.TaskRecord) bool {
		return r.SessionID != "" && (r.ContinuedOn == b.ServerID() || r.ServerID == b.ServerID())
	})
	if list, _ := b.store.ListWorkspaces(true); len(list) != 1 {
		t.Errorf("the host has %d workspaces, want one", len(list))
	}
}

// Work that waits at the control computer goes on with the next one, whether the former one answers or is gone, and starts once.
func TestWaitingWorkFollowsTheControlComputer(t *testing.T) {
	defer func(d, wait time.Duration) { hostRelink, placementWait = d, wait }(hostRelink, placementWait)
	// A standby takes longer than work waits for a host that is not busy.
	placementWait = time.Second
	for name, c := range map[string]struct{ gone, closed, late bool }{
		"handed over": {},
		"gone":        {gone: true},
		// The computer that was asked takes no automatic work itself.
		"gone, asked on a closed computer":                  {gone: true, closed: true},
		"gone, asked on a closed computer, taken over late": {gone: true, closed: true, late: true},
	} {
		gone := c.gone
		t.Run(name, func(t *testing.T) {
			hostRelink = 2 * time.Second
			if !gone {
				hostRelink = 2 * time.Minute
			}
			ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
			defer cancel()
			control, a, b := newControlledHosts(t, ctx)
			for _, h := range []*placedHost{control, a, b} {
				h.cpu.Store(95)
			}
			if c.closed {
				a.setPlacement(t, ctx, func(c *protocol.PlacementConfig) { c.Disabled = true })
			}
			control.conn.placer.Refresh(ctx)
			type answer struct {
				resp protocol.CreateWorkspaceResponse
				err  error
			}
			done := make(chan answer, 1)
			go func() {
				resp, err := a.placeWorkspace(ctx, nil, a.request("Hello"))
				done <- answer{resp, err}
			}()
			waitFor(t, 20*time.Second, "the work to wait at the control computer", func() bool {
				control.conn.asks.mu.Lock()
				defer control.conn.asks.mu.Unlock()
				return len(control.conn.asks.ends) == 1
			})
			if gone {
				control.Close()
			}
			if c.late {
				// Longer than the computer that was asked waits for the link.
				select {
				case got := <-done:
					t.Fatalf("the work ended before another computer took over: %+v, %v", got.resp.Host, got.err)
				case <-time.After(2 * hostRelink):
				}
			}
			if _, err := b.cl.ControlPromote(ctx); err != nil {
				t.Fatal(err)
			}
			b.cpu.Store(5)
			got := <-done
			if got.err != nil || got.resp.Host == nil || got.resp.Host.ServerID != b.ServerID() {
				t.Fatalf("placed on %+v, %v; want the new control computer", got.resp.Host, got.err)
			}
			records, err := a.store.OwnTaskRecords(a.ServerID())
			if err != nil || len(records) != 1 || records[0].Status == protocol.TaskFailed {
				t.Errorf("records %+v, %v", records, err)
			}
			for _, h := range []*placedHost{a, b} {
				want := 0
				if h == b {
					want = 1
				}
				if list, err := h.store.ListWorkspaces(true); err != nil || len(list) != want {
					t.Errorf("%d workspaces, %v; want %d", len(list), err, want)
				}
			}
		})
	}
}

// Work for which the lost control computer had found a host may be at work there, so it is not started again.
func TestStartedWorkIsNotPlacedAgain(t *testing.T) {
	d := newFleetDaemon(t).start(t)
	lost := fmt.Errorf("the control computer was asked for a host: %w", hub.ErrHostNotConnected)
	if err := d.store.SavePlacementReceipt("k", store.PlacementReceipt{HostID: "c", ByControl: true}); err != nil {
		t.Fatal(err)
	}
	if !d.notPlaced(t.Context(), lost, "c", "k") {
		t.Error("work that only waited is lost")
	}
	d.noteStarting("k")
	if d.notPlaced(t.Context(), lost, "c", "k") {
		t.Error("work that had a host would start twice")
	}
	if !d.notPlaced(t.Context(), errControlMoved, "c", "k") {
		t.Error("the former control computer says that it did not start the work")
	}
	if d.notPlaced(t.Context(), errors.New("no host has room"), "c", "k") {
		t.Error("a refusal is asked for again")
	}
}

func TestWorkGoesOnWithoutTheControlComputer(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	control, a, b := newControlledHosts(t, ctx)
	control.Close()
	waitFor(t, 20*time.Second, "the loss of the control computer", func() bool { _, _, err := a.controlLink(); return err != nil })
	resp, err := a.cl.CreateWorkspace(ctx, a.request("Hello"))
	if err != nil || resp.Host != nil || !strings.HasSuffix(resp.PlacedBecause, ", which places new work, does not answer") {
		t.Fatalf("placed on %+v because %q, %v", resp.Host, resp.PlacedBecause, err)
	}
	if st, err := a.cl.PlacementStatus(ctx); err != nil || st.Control == nil || st.Control.Online || !strings.Contains(st.Why, "does not answer") {
		t.Errorf("status %+v, %v", st, err)
	}
	if _, err := a.cl.ControlStatus(ctx); err == nil || !strings.Contains(err.Error(), "kaji control promote") {
		t.Errorf("control status: %v", err)
	}
	// Only the control computer reads the records of all hosts, so without it the board says whose are missing.
	if board, err := a.cl.TaskBoard(ctx, protocol.TaskBoardRequest{}); err != nil || len(board.Hosts) != 3 || board.Hosts[1].ServerID != control.ServerID() || board.Hosts[1].Online || board.Hosts[2].ServerID != b.ServerID() || board.Hosts[2].Error == "" {
		t.Errorf("the board knows of %+v, %v", board.Hosts, err)
	}
	if list, err := a.cl.ListTasks(ctx, protocol.TaskListRequest{Hosts: []string{control.ServerID()}}); err != nil || len(list.Hosts) != 3 {
		t.Errorf("the list knows of %+v, %v", list.Hosts, err)
	}

	before, err := b.cl.ControlPromote(ctx)
	if err != nil || before.ServerID != control.ServerID() || before.Online {
		t.Fatalf("promote: %+v, %v", before, err)
	}
	if !b.isControl() || !b.control.on() {
		t.Fatal("the promoted computer has not taken over")
	}
	waitFor(t, 40*time.Second, "the other computer to follow", func() bool {
		_, _, err := a.controlLink()
		return err == nil && a.conn.fleet.Control() == b.ServerID()
	})
	a.cpu.Store(70)
	b.cpu.Store(5)
	b.conn.placer.Refresh(ctx)
	if resp, err = a.cl.CreateWorkspace(ctx, a.request("Hello")); err != nil || resp.Host == nil || resp.Host.ServerID != b.ServerID() {
		t.Errorf("placed on %+v, %v; want the new control computer", resp.Host, err)
	}
}

// One daemon is the control computer, only it has a link to every other one, and one that comes back does not take the role again.
func TestThereIsOneControlComputer(t *testing.T) {
	d := startFleet(t, 4)
	for i, name := range []string{"b", "c", "d"} {
		d[0].add(t, name, d[i+1])
	}
	wantMesh(t, d...)
	follow := func(control *fleetDaemon, others ...*fleetDaemon) {
		t.Helper()
		waitFor(t, 60*time.Second, "one control computer", func() bool {
			for _, o := range others {
				if _, _, err := o.controlLink(); err != nil || o.conn.fleet.Control() != control.ServerID() || o.control.on() {
					return false
				}
			}
			return control.isControl()
		})
	}
	follow(d[0], d[1:]...)
	waitFor(t, 20*time.Second, "the workers to need no link to each other", func() bool {
		for _, o := range d[1:] {
			for _, other := range d[1:] {
				if h, ok := o.host(t, other); o != other && (!ok || h.Status != "online" || o.conn.fleet.Standing(h)) {
					return false
				}
			}
		}
		return true
	})
	d[0].Close()
	if _, err := d[1].cl.ControlPromote(t.Context()); err != nil {
		t.Fatal(err)
	}
	follow(d[1], d[2], d[3])
	d[0].start(t)
	follow(d[1], d[0], d[2], d[3])
}

// The receiver of the former control computer hears once that the control moved and where to, also when that computer was away meanwhile. Otherwise its readers wait for events that never come.
func TestTheFormerControlComputerTellsItsReceiver(t *testing.T) {
	for _, away := range []bool{false, true} {
		t.Run(fmt.Sprint("away=", away), func(t *testing.T) {
			t.Parallel()
			recv := newReceiverBench(t)
			d := startFleet(t, 2)
			if _, err := d[0].cfgMgr.UpdateConfig(func(c *protocol.DaemonConfig) {
				// A list of events does not leave it out.
				c.ControlCenter = protocol.ControlCenterConfig{Enabled: true, WebhookURL: recv.url, Events: []string{protocol.HookSessionQuestion}}
			}); err != nil {
				t.Fatal(err)
			}
			d[0].add(t, "b", d[1])
			wantMesh(t, d...)
			d[0].control.tick(time.Now())
			waitFor(t, 20*time.Second, "the role", func() bool { return d[0].control.on() && !d[1].isControl() })
			if away {
				d[0].Close()
			}
			if _, err := d[1].cl.ControlPromote(t.Context()); err != nil {
				t.Fatal(err)
			}
			if away {
				d[0].start(t)
			}
			moved := recv.waitType(protocol.HookControlMoved)
			if moved.Control == nil || moved.Control.ServerID != d[1].ServerID() || moved.ServerID != d[0].ServerID() || moved.Severity != protocol.SeverityWarning {
				t.Errorf("event %+v, control %+v", moved, moved.Control)
			}
			if !strings.HasPrefix(moved.Summary, "The control moved to "+moved.Control.Name+". ") {
				t.Errorf("summary %q", moved.Summary)
			}
			// Later changes of the hosts say it no second time.
			d[0].control.hostsChanged()
			d[0].control.tick(time.Now())
			// What happens on this computer itself goes to the new control computer only.
			d[0].asks("later")
			waitFor(t, 5*time.Second, "the events to be delivered", func() bool { return d[0].control.sender.Delivery().Waiting == 0 })
			n := 0
			for _, body := range recv.bodies() {
				n += strings.Count(body, `"type":"control.moved"`)
			}
			if n != 1 {
				t.Errorf("told %d times", n)
			}
			if last := recv.bodies()[len(recv.bodies())-1]; !strings.Contains(last, `"type":"control.moved"`) {
				t.Errorf("after the move came %s", last)
			}
		})
	}
}

// Promoting a computer turns its control center on. That is no second choice, which would take the role back from one that was promoted right after it.
func TestAPromotedComputerLeavesTheRoleToTheNext(t *testing.T) {
	d := startFleet(t, 2)
	d[0].add(t, "b", d[1])
	wantMesh(t, d...)
	waitFor(t, 10*time.Second, "the role", func() bool { return d[0].isControl() && !d[1].isControl() })
	for _, promoted := range []*fleetDaemon{d[1], d[0]} {
		if _, err := promoted.cl.ControlPromote(t.Context()); err != nil {
			t.Fatal(err)
		}
		waitFor(t, 20*time.Second, "both to follow", func() bool {
			return d[0].conn.fleet.Control() == promoted.ServerID() && d[1].conn.fleet.Control() == promoted.ServerID()
		})
	}
	d[1].control.tick(time.Now())
	if d[1].isControl() || !d[0].isControl() {
		t.Error("the computer that was promoted first took the role back")
	}
}

// A link that another daemon opened gets this daemon's own answer, so that two daemons that disagree about the role do not ask each other.
func TestALinkIsNotPassedOn(t *testing.T) {
	d := startFleet(t, 2)
	d[0].add(t, "b", d[1])
	wantMesh(t, d...)
	waitFor(t, 10*time.Second, "the role", func() bool { return !d[1].isControl() })
	link := dialTestClient(t, t.Context(), client.Options{URL: d[1].WSURL(), ClientType: protocol.ClientCLI, ClientName: "Kaji host link"}, client.EventHandlers{})
	st, err := link.PlacementStatus(t.Context())
	if err != nil || len(st.Hosts) != 1 {
		t.Errorf("a link was answered with %+v, %v", st, err)
	}
	var fleet protocol.FleetStatus
	if err := link.Call(t.Context(), protocol.MsgFleetStatusReq, nil, &fleet); err != nil || len(fleet.Nodes) != 1 {
		t.Errorf("a link was answered with %+v, %v", fleet, err)
	}
}

// A host that is not told of the fleet, as a cloud node, does not advise to make it a control center: that would follow only itself.
func TestAHostOutsideTheFleetNamesWhereToRead(t *testing.T) {
	d := startFleet(t, 1)[0]
	if _, err := d.cl.ControlEvents(t.Context(), protocol.ControlEventsRequest{}); err == nil || !strings.Contains(err.Error(), "control_center.enabled") {
		t.Errorf("alone: %v", err)
	}
	dialTestClient(t, t.Context(), client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI, ClientName: "Kaji host link"}, client.EventHandlers{})
	if _, err := d.cl.ControlEvents(t.Context(), protocol.ControlEventsRequest{}); err == nil || strings.Contains(err.Error(), "control_center.enabled") || !strings.Contains(err.Error(), "on the control computer") {
		t.Errorf("as a host of another computer: %v", err)
	}
}

// A standby takes over once most of the fleet has lost the control computer, and not while another computer still reaches it.
func TestAStandbyTakesOver(t *testing.T) {
	defer func(after, tick time.Duration) { failoverAfter, failoverTick = after, tick }(failoverAfter, failoverTick)
	failoverAfter, failoverTick = 500*time.Millisecond, 100*time.Millisecond
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	control, a, b := newControlledHosts(t, ctx)
	yes, worker := true, protocol.HostRoleWorker
	if _, err := b.cl.ChangePlacement(ctx, protocol.PlacementChange{Standby: &yes}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.cl.ChangePlacement(ctx, protocol.PlacementChange{Role: &worker}); err == nil {
		t.Error("a standby became a worker")
	}
	if _, err := a.cl.ChangePlacement(ctx, protocol.PlacementChange{Role: &worker}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.cl.ControlPromote(ctx); err == nil || !strings.Contains(err.Error(), "role worker") {
		t.Errorf("a worker was promoted: %v", err)
	}
	if err := b.controlGone(ctx, control.ServerID()); err == nil || !strings.Contains(err.Error(), "still reaches it") {
		t.Errorf("the others say of a control computer that answers: %v", err)
	}
	time.Sleep(3 * failoverAfter)
	if b.isControl() {
		t.Fatal("the standby took over from a control computer that answers")
	}

	control.Close()
	waitFor(t, 60*time.Second, "the standby to take over", func() bool {
		_, _, err := a.controlLink()
		return b.isControl() && b.control.on() && err == nil && a.conn.fleet.Control() == b.ServerID()
	})
	a.cpu.Store(5)
	b.cpu.Store(70)
	b.conn.placer.Refresh(ctx)
	if resp, err := b.cl.CreateWorkspace(ctx, b.request("Hello")); err != nil || resp.Host == nil || resp.Host.ServerID != a.ServerID() {
		t.Errorf("the new control computer placed on %+v, %v", resp.Host, err)
	}
}

// Without a majority nobody takes over: the two computers may only have lost each other.
func TestAStandbyOfTwoWaitsForAPerson(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	control, b, _ := newPlacedHosts(t, ctx, 4)
	waitFor(t, 20*time.Second, "the role", func() bool { return control.isControl() && !b.isControl() })
	control.Close()
	if err := b.controlGone(ctx, control.ServerID()); err == nil || !strings.Contains(err.Error(), "only 1 of 2") {
		t.Errorf("a fleet of two agreed: %v", err)
	}
}
