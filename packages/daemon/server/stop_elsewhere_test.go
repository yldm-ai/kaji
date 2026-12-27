//go:build !js

package server

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// gate passes connections on to a daemon while it is open. A closed one ends them and lets nobody through, as with a computer that has left the network.
type gate struct {
	ln net.Listener

	mu     sync.Mutex
	closed bool
	conns  []net.Conn
}

func newGate(t *testing.T, addr string) *gate {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	g := &gate{ln: ln}
	t.Cleanup(func() { _ = ln.Close(); g.set(false) })
	go func() {
		for {
			in, err := ln.Accept()
			if err != nil {
				return
			}
			out, err := net.Dial("tcp", addr)
			g.mu.Lock()
			if err != nil || g.closed {
				_ = in.Close()
				if err == nil {
					_ = out.Close()
				}
				g.mu.Unlock()
				continue
			}
			g.conns = append(g.conns, in, out)
			g.mu.Unlock()
			for _, way := range [][2]net.Conn{{in, out}, {out, in}} {
				go func() { _, _ = io.Copy(way[0], way[1]); _ = way[0].Close() }()
			}
		}
	}()
	return g
}

func (g *gate) set(open bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.closed = !open
	if !open {
		for _, c := range g.conns {
			_ = c.Close()
		}
		g.conns = nil
	}
}

// hangs keeps the demo agent at work until it is stopped. A question for permission would not: what is low in risk is approved for sessions that another one gave their work.
const hangs = "hang forever"

// farHosts are a daemon with a lead at work and another one, to which it is linked through a gate.
type farHosts struct {
	here, there     *Daemon
	hereCl, thereCl *client.Client
	gate            *gate
	host            string
	lead            string
	workspace       string
	mcp             *sdkmcp.ClientSession
}

func startFarHosts(t *testing.T) *farHosts {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	f := &farHosts{}
	ctx := t.Context()
	start := func() (*Daemon, *client.Client) {
		d, err := Start(Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { d.Close() })
		return d, dialTestClient(t, ctx, client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	}
	f.here, f.hereCl = start()
	f.there, f.thereCl = start()
	f.gate = newGate(t, f.there.Addr())
	h, err := f.hereCl.AddHubHost(ctx, protocol.ConnectedHost{Name: "Studio", URL: "ws://" + f.gate.ln.Addr().String() + "/ws"})
	if err != nil {
		t.Fatal(err)
	}
	f.host = h.ID
	waitFor(t, 10*time.Second, "the link", func() bool { _, _, err := f.here.conn.links.Client(h.ID); return err == nil })
	ws, err := f.thereCl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	f.workspace = ws.Workspace.ID
	lead, err := f.here.sessions.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo", Mode: "default"}, Prompt: hangs})
	if err != nil {
		t.Fatal(err)
	}
	f.lead = lead.ID
	f.mcp, err = connectSessionMCP(ctx, "http://"+f.here.Addr()+"/mcp/sessions?callerSessionId="+lead.ID, f.here.sessions.SessionToken(lead.ID))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.mcp.Close() })
	return f
}

// call runs a tool of the lead and returns what it says.
func (f *farHosts) call(t *testing.T, tool string, args map[string]any) (string, bool) {
	t.Helper()
	res, err := f.mcp.CallTool(t.Context(), &sdkmcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		t.Fatal(err)
	}
	return res.Content[0].(*sdkmcp.TextContent).Text, !res.IsError
}

// startSubagent has the lead start a subagent on the other host, which works until it is stopped.
func (f *farHosts) startSubagent(t *testing.T, title string) string {
	t.Helper()
	text, ok := f.call(t, "create_session", map[string]any{"server_id": f.host, "workspaceId": f.workspace, "provider": "demo", "modeId": "default", "title": title, "initialPrompt": hangs})
	var made protocol.SessionSnapshot
	if err := json.Unmarshal([]byte(text), &made); !ok || err != nil || made.ID == "" {
		t.Fatalf("create_session: %s (%v)", text, err)
	}
	f.waitWorks(t, made.ID)
	return made.ID
}

func (f *farHosts) works(id string) bool {
	snap, _ := f.there.sessions.Get(id)
	return snap.ActiveTurnID != ""
}

func (f *farHosts) waitWorks(t *testing.T, id string) {
	t.Helper()
	waitFor(t, 10*time.Second, "the subagent to work", func() bool { return f.works(id) })
}

// takeOver has the user go on with a subagent on its own computer.
func (f *farHosts) takeOver(t *testing.T, id string) {
	t.Helper()
	const text = "I go on with this: hang forever"
	if _, err := f.thereCl.SendMessage(t.Context(), protocol.SendSessionMessageRequest{SessionID: id, Text: text, ActiveTurnBehavior: protocol.ActiveTurnInterrupt}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 10*time.Second, "the user's turn", func() bool {
		snap, _ := f.there.sessions.Get(id)
		return snap.ActiveTurnID != "" && snap.LastUserText == text && len(snap.QueuedMessages) == 0
	})
}

// said lists the states of the subagents that the lead's conversation tells.
func (f *farHosts) said(t *testing.T) (states []string) {
	t.Helper()
	rows, _, _, err := f.here.store.FetchTimeline(f.lead, 0, 1000, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if s := r.Item.RemoteStop; s != nil {
			states = append(states, s.Title+" "+s.State+" "+s.HostName)
		}
	}
	return states
}

func TestStopReachesASubagentOnAnotherComputer(t *testing.T) {
	f := startFarHosts(t)
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	sub, taken := f.startSubagent(t, "Alpha"), f.startSubagent(t, "Taken")
	own, err := f.thereCl.CreateSession(ctx, protocol.CreateSessionRequest{WorkspaceID: f.workspace, Config: protocol.SessionConfig{Provider: "demo", Mode: "default"}, Prompt: hangs})
	if err != nil {
		t.Fatal(err)
	}
	f.takeOver(t, taken)
	f.waitWorks(t, own.ID)

	if err := f.hereCl.AbortSession(ctx, f.lead); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 10*time.Second, "the subagent to stop", func() bool { return !f.works(sub) })
	time.Sleep(200 * time.Millisecond)
	if !f.works(taken) || !f.works(own.ID) {
		t.Errorf("stopped too: taken over %t, the user's own %t", !f.works(taken), !f.works(own.ID))
	}
	if said := f.said(t); len(said) != 0 {
		t.Errorf("the conversation says %q about subagents that were stopped at once", said)
	}
	if text, ok := f.call(t, "create_session", map[string]any{"server_id": f.host, "workspaceId": f.workspace, "provider": "demo", "initialPrompt": "Hello"}); ok {
		t.Errorf("a stopped lead started another one: %s", text)
	}
}

func TestStopWaitsForAComputerThatIsAway(t *testing.T) {
	f := startFarHosts(t)
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	sub, taken := f.startSubagent(t, "Alpha"), f.startSubagent(t, "Taken")
	f.gate.set(false)
	waitFor(t, 10*time.Second, "the link to be lost", func() bool { _, _, err := f.here.conn.links.Client(f.host); return err != nil })
	if err := f.hereCl.AbortSession(ctx, f.lead); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 20*time.Second, "the conversation to say that they go on", func() bool { return len(f.said(t)) == 2 })
	if said := f.said(t); !slices.Contains(said, "Alpha waiting Studio") || !slices.Contains(said, "Taken waiting Studio") {
		t.Fatalf("the conversation says %q", said)
	}
	if !f.works(sub) {
		t.Fatal("the subagent stopped by itself")
	}
	f.takeOver(t, taken)
	f.gate.set(true)
	waitFor(t, 40*time.Second, "the subagent to stop once its computer is back", func() bool { return !f.works(sub) })
	waitFor(t, 10*time.Second, "the conversation to say so", func() bool { return len(f.said(t)) == 4 })
	if said := f.said(t); !slices.Contains(said, "Alpha stopped Studio") || !slices.Contains(said, "Taken left Studio") {
		t.Fatalf("the conversation says %q", said)
	}
	if !f.works(taken) {
		t.Error("the subagent the user went on with was stopped")
	}
}

// What the lead writes to its subagent there does not count as the user's.
func TestAFollowUpKeepsTheSubagentItsLeads(t *testing.T) {
	f := startFarHosts(t)
	sub := f.startSubagent(t, "Alpha")
	if err := f.there.sessions.Abort(sub); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 10*time.Second, "its first turn to end", func() bool { return !f.works(sub) })
	if text, ok := f.call(t, "send_session_message", map[string]any{"server_id": f.host, "sessionId": sub, "text": hangs}); !ok {
		t.Fatal(text)
	}
	f.waitWorks(t, sub)
	if err := f.hereCl.AbortSession(t.Context(), f.lead); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 10*time.Second, "the subagent to stop", func() bool { return !f.works(sub) })
	if text, ok := f.call(t, "send_session_message", map[string]any{"server_id": f.host, "sessionId": sub, "text": hangs}); ok || !strings.Contains(text, "the user stopped this session") {
		t.Errorf("a stopped lead sent more work: %s", text)
	}
}

// A lead that lets Kaji choose the computer does not know where its subagent runs.
func TestStopReachesAPlacedSubagent(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	here, there, _ := newPlacedHosts(t, ctx, 4)
	for _, h := range []*placedHost{there, here} {
		here.cpu.Store(70)
		there.cpu.Store(70)
		h.cpu.Store(5)
		here.conn.placer.Refresh(ctx)
		lead, err := here.sessions.Create(protocol.CreateSessionRequest{Cwd: here.repo, Config: protocol.SessionConfig{Provider: "demo", Mode: "default"}, Prompt: hangs})
		if err != nil {
			t.Fatal(err)
		}
		f := &farHosts{}
		if f.mcp, err = connectSessionMCP(ctx, "http://"+here.Addr()+"/mcp/sessions?callerSessionId="+lead.ID, here.sessions.SessionToken(lead.ID)); err != nil {
			t.Fatal(err)
		}
		text, ok := f.call(t, "create_session", map[string]any{"server_id": "auto", "modeId": "default", "initialPrompt": hangs})
		var made struct {
			SessionID string `json:"sessionId"`
		}
		if err := json.Unmarshal([]byte(text), &made); !ok || err != nil || made.SessionID == "" {
			t.Fatalf("create_session: %s (%v)", text, err)
		}
		works := func() bool { snap, _ := h.sessions.Get(made.SessionID); return snap.ActiveTurnID != "" }
		waitFor(t, 10*time.Second, "the subagent to work", works)
		if err := here.cl.AbortSession(ctx, lead.ID); err != nil {
			t.Fatal(err)
		}
		waitFor(t, 10*time.Second, "the subagent to stop", func() bool { return !works() })
		f.mcp.Close()
	}
}
