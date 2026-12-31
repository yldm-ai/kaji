//go:build !js

package server

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// A computer that takes connections while its daemon has no time to answer is busy: nobody is told that it is offline until it takes none.
func TestABusyHostIsNotReportedOffline(t *testing.T) {
	center, cl, events := startControlCenter(t, "[host.offline]")
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var conns []net.Conn
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			conns = append(conns, c)
			mu.Unlock()
		}
	}()
	away := func() {
		_ = ln.Close()
		mu.Lock()
		defer mu.Unlock()
		for _, c := range conns {
			_ = c.Close()
		}
	}
	defer away()
	h, err := cl.AddHubHost(t.Context(), protocol.ConnectedHost{Name: "slow", URL: "ws://" + ln.Addr().String() + "/ws"})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, 30*time.Second, "the host to be busy", func() bool { return center.conn.links.Busy(h.ID) })
	// The first look is after the default 15 seconds, about 5 from here, and then one follows every second.
	if _, err := center.cfgMgr.SetConfigValue("control_center.offline_after", "1s"); err != nil {
		t.Fatal(err)
	}
	drained := func() bool {
		select {
		case ev := <-events:
			return ev.Type == protocol.HookHostOffline
		default:
			return false
		}
	}
	for end := time.Now().Add(9 * time.Second); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		if drained() {
			t.Fatal("a busy host was reported offline")
		}
	}
	away()
	nextControlEvent(t, events, "the host to be offline", func(ev protocol.HookEvent) bool { return ev.Type == protocol.HookHostOffline && ev.HostName == "slow" })
}

// A computer whose daemon takes every connection and drops it at once is reported offline, once, and not as back at each connection.
func TestAHostThatDropsEveryConnectionIsReportedOffline(t *testing.T) {
	center, cl, events := startControlCenter(t, "[host.offline, host.online]")
	// Longer than the pause after a failed attempt, or the next connection, which is still taken for a restart, counts as the host coming back.
	if _, err := center.cfgMgr.SetConfigValue("control_center.offline_after", "8s"); err != nil {
		t.Fatal(err)
	}
	var conns atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		// A loaded computer loses a connection also before it is complete, which is an attempt that failed.
		if conns.Add(1) == 2 {
			return
		}
		if _, _, err := conn.Read(r.Context()); err != nil {
			return
		}
		info, _ := json.Marshal(protocol.ServerInfoPayload{Status: "server_info", ServerID: "dropping", Version: "1.2.3", ProtocolVersion: protocol.ProtocolVersion})
		b, _ := json.Marshal(protocol.Envelope{Type: protocol.EnvelopeStatus, Payload: info})
		_ = conn.Write(r.Context(), websocket.MessageText, b)
		time.Sleep(50 * time.Millisecond)
	}))
	t.Cleanup(srv.Close)
	if _, err := cl.AddHubHost(t.Context(), protocol.ConnectedHost{Name: "dropping", URL: "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws"}); err != nil {
		t.Fatal(err)
	}
	nextControlEvent(t, events, "the host to be offline", func(ev protocol.HookEvent) bool {
		if ev.Type == protocol.HookHostOnline {
			t.Fatal("reported as back before it was reported offline")
		}
		return ev.Type == protocol.HookHostOffline && ev.HostName == "dropping"
	})
	// The next connection comes within the pause of five seconds.
	select {
	case ev := <-events:
		t.Errorf("reported again: %s", ev.Type)
	case <-time.After(8 * time.Second):
	}
}

func TestEnqueuePongDoesNotDisconnectFullQueueAndKeepsLatest(t *testing.T) {
	c := &wsClient{
		sendCh: make(chan outboundFrame, 2),
		pongCh: make(chan []byte, 1),
	}
	c.sendCh <- outboundFrame{msgType: websocket.MessageText, data: []byte("f1")}
	c.sendCh <- outboundFrame{msgType: websocket.MessageText, data: []byte("f2")}
	c.enqueuePong([]byte(`{"type":"pong","timestamp":1}`))
	c.enqueuePong([]byte(`{"type":"pong","timestamp":2}`))
	if c.closedFlag.Load() {
		t.Fatal("enqueuePong closed client when sendCh was full")
	}
	select {
	case got := <-c.pongCh:
		if string(got) != `{"type":"pong","timestamp":2}` {
			t.Fatalf("pongCh = %q, want latest pong", got)
		}
	default:
		t.Fatal("pongCh was empty")
	}
}

type priorityTransport struct {
	reads   chan []byte
	gate    chan struct{}
	writes  chan []byte
	closed  chan struct{}
	closeMu sync.Mutex
}

func (p *priorityTransport) Read(ctx context.Context) (websocket.MessageType, []byte, error) {
	select {
	case data, ok := <-p.reads:
		if !ok {
			return 0, nil, context.Canceled
		}
		return websocket.MessageText, data, nil
	case <-p.closed:
		return 0, nil, context.Canceled
	case <-ctx.Done():
		return 0, nil, ctx.Err()
	}
}

func (p *priorityTransport) Write(ctx context.Context, _ websocket.MessageType, data []byte) error {
	select {
	case <-p.gate:
	case <-p.closed:
		return context.Canceled
	case <-ctx.Done():
		return ctx.Err()
	}
	cp := append([]byte(nil), data...)
	select {
	case p.writes <- cp:
		return nil
	case <-p.closed:
		return context.Canceled
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (p *priorityTransport) Close(websocket.StatusCode, string) error {
	p.closeMu.Lock()
	defer p.closeMu.Unlock()
	select {
	case <-p.closed:
	default:
		close(p.closed)
	}
	return nil
}

// A pong arriving while outbound frames are queued is written ahead of the backlog.
func TestServeTransportWritesPongAheadOfQueuedFrames(t *testing.T) {
	d, err := Start(Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)

	tr := &priorityTransport{
		reads:  make(chan []byte, 4),
		gate:   make(chan struct{}),
		writes: make(chan []byte, 32),
		closed: make(chan struct{}),
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		d.serveTransport(t.Context(), tr, connMeta{remoteAddr: "127.0.0.1:12345"})
	}()
	t.Cleanup(func() {
		_ = tr.Close(websocket.StatusNormalClosure, "")
		<-done
	})

	var c *wsClient
	waitFor(t, 5*time.Second, "client registration", func() bool {
		snap := d.clientsSnapshot()
		if len(snap) == 1 {
			c = snap[0]
			return true
		}
		return false
	})

	// Queue several regular frames while the transport write is gated on frame 0.
	for i := range 5 {
		b, _ := json.Marshal(map[string]any{"type": "filler", "seq": i})
		c.enqueue(websocket.MessageText, b)
	}
	// Send a ping through the read loop while frames 1..4 remain buffered in sendCh.
	tr.reads <- []byte(`{"type":"ping","timestamp":4242}`)
	waitFor(t, 5*time.Second, "pong to be queued", func() bool { return len(c.pongCh) == 1 })

	// Unblock writes and check the order: frame 0 was already in flight, then pong must jump ahead of queued fillers.
	close(tr.gate)
	var frames []string
	for range 6 {
		select {
		case b := <-tr.writes:
			frames = append(frames, string(b))
		case <-time.After(5 * time.Second):
			t.Fatalf("timed out waiting for frames, got %d: %v", len(frames), frames)
		}
	}
	pongIdx := -1
	for i, f := range frames {
		if f == `{"type":"pong","timestamp":4242}` {
			pongIdx = i
			break
		}
	}
	if pongIdx < 0 {
		t.Fatalf("pong not written; got %v", frames)
	}
	if pongIdx > 1 {
		t.Fatalf("pong was written at index %d behind queued frames (want <= 1): %v", pongIdx, frames)
	}
}
