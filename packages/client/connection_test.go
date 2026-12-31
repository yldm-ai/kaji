//go:build !js

package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
)

// tunnelPeer is the daemon's end of a net tunnel whose client end a test reads and writes.
type tunnelPeer struct {
	t   *testing.T
	ctx context.Context
	tr  *benchTunnelTransport
}

func newTunnelPeer(t *testing.T) (*NetTunnel, *tunnelPeer) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	t.Cleanup(cancel)
	near, far := newBenchTunnelTransportPair()
	nt := newNetTunnel(near)
	t.Cleanup(func() { _ = nt.Close() })
	return nt, &tunnelPeer{t: t, ctx: ctx, tr: far}
}

func (p *tunnelPeer) send(f protocol.NetTunnelFrame) {
	p.t.Helper()
	raw, err := protocol.EncodeNetTunnelFrame(f)
	if err != nil {
		p.t.Fatal(err)
	}
	if err := p.tr.Write(p.ctx, websocket.MessageBinary, raw); err != nil {
		p.t.Fatal(err)
	}
}

// next returns the client's next frame that match accepts.
func (p *tunnelPeer) next(what string, match func(protocol.NetTunnelFrame) bool) protocol.NetTunnelFrame {
	p.t.Helper()
	for {
		_, raw, err := p.tr.Read(p.ctx)
		if err != nil {
			p.t.Fatalf("the client sent no %s: %v", what, err)
		}
		f, err := protocol.DecodeNetTunnelFrame(raw)
		if err != nil {
			p.t.Fatal(err)
		}
		if match(f) {
			return f
		}
	}
}

func (p *tunnelPeer) sendData(id uint32, bytesTotal int) {
	p.t.Helper()
	chunk := make([]byte, protocol.NetTunnelMaxDataPayload)
	for sent := 0; sent < bytesTotal; sent += len(chunk) {
		p.send(protocol.NetTunnelFrame{Type: protocol.NetTunnelData, StreamID: id, Data: chunk})
	}
}

// synced returns once the client has handled every frame sent so far.
func (p *tunnelPeer) synced() {
	p.t.Helper()
	p.send(protocol.NetTunnelFrame{Type: protocol.NetTunnelPing, Data: []byte("sync")})
	p.next("pong", func(f protocol.NetTunnelFrame) bool { return f.Type == protocol.NetTunnelPong })
}

func (p *tunnelPeer) dial(nt *NetTunnel) *TunnelConn {
	p.t.Helper()
	type dialed struct {
		conn io.Closer
		err  error
	}
	done := make(chan dialed, 1)
	go func() {
		conn, err := nt.Dial(p.ctx, "localhost", 80)
		done <- dialed{conn, err}
	}()
	open := p.next("open", func(f protocol.NetTunnelFrame) bool { return f.Type == protocol.NetTunnelOpen })
	p.send(protocol.NetTunnelFrame{Type: protocol.NetTunnelOpened, StreamID: open.StreamID, Window: protocol.NetTunnelInitialStreamWindow})
	d := <-done
	if d.err != nil {
		p.t.Fatal(d.err)
	}
	return d.conn.(*TunnelConn)
}

// wantConnCredit waits until the client gave n bytes back to the window that all streams share.
func (p *tunnelPeer) wantConnCredit(n int) {
	p.t.Helper()
	for got := 0; got < n; {
		f := p.next("credit for the connection", func(f protocol.NetTunnelFrame) bool {
			return f.Type == protocol.NetTunnelWindowUpdate && f.StreamID == 0
		})
		got += int(f.Window)
	}
}

// All streams of a tunnel share one window, so bytes that nobody reads any more must be given back to it, or the tunnel stops after enough cancelled downloads.
func TestNetTunnelCreditsDataOfAClosedStream(t *testing.T) {
	nt, daemon := newTunnelPeer(t)
	s := daemon.dial(nt)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	// What was on its way when the client closed the stream.
	daemon.sendData(s.id, clientConnWindowUpdateThreshold)
	daemon.wantConnCredit(clientConnWindowUpdateThreshold)
}

func TestNetTunnelCreditsDataReadAfterTheDaemonClosed(t *testing.T) {
	nt, daemon := newTunnelPeer(t)
	s := daemon.dial(nt)
	daemon.sendData(s.id, clientConnWindowUpdateThreshold)
	daemon.send(protocol.NetTunnelFrame{Type: protocol.NetTunnelClose, StreamID: s.id, Reason: protocol.NetTunnelCloseNormal})
	daemon.synced()
	got, err := io.Copy(io.Discard, s)
	if err != nil || got != clientConnWindowUpdateThreshold {
		t.Fatalf("read %d bytes, %v", got, err)
	}
	daemon.wantConnCredit(clientConnWindowUpdateThreshold)
}

// A host is closed while a file still arrives from it: frames keep coming until Close has returned, so that some of them meet it. Under -race this also fails without a panic.
func TestCloseWhileAFileArrives(t *testing.T) {
	frame := protocol.EncodeFileTransferFrame(protocol.FileOpChunk, 1, []byte("part"))
	for range 5000 {
		c := New(Options{}, EventHandlers{})
		c.fileStreams[1] = &pendingFileStream{ch: make(chan protocol.FileTransferFrame, 64)}
		arriving, closed := make(chan struct{}), make(chan struct{})
		var wg sync.WaitGroup
		wg.Go(func() {
			c.dispatchBinary(bytes.Clone(frame))
			close(arriving)
			for {
				select {
				case <-closed:
					return
				default:
					c.dispatchBinary(bytes.Clone(frame))
				}
			}
		})
		<-arriving
		_ = c.Close()
		close(closed)
		wg.Wait()
	}
}

// scriptedDaemon answers hello and then the requests in replies, each with the frames listed for its type. A frame without a type ends the connection.
func scriptedDaemon(t *testing.T, handlers EventHandlers, replies map[string][]protocol.SessionMessage) *Client {
	t.Helper()
	return askedDaemon(t, handlers, replies, func(string, json.RawMessage) {})
}

// askedDaemon is a scriptedDaemon that calls asked with each request before it answers.
func askedDaemon(t *testing.T, handlers EventHandlers, replies map[string][]protocol.SessionMessage, asked func(msgType string, data json.RawMessage)) *Client {
	t.Helper()
	tr := newBenchMemTransport(16)
	send := func(kind protocol.EnvelopeType, payload any) {
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Error(err)
			return
		}
		frame, _ := json.Marshal(protocol.Envelope{Type: kind, Payload: raw})
		tr.readCh <- benchFrame{typ: websocket.MessageText, data: frame}
	}
	go func() {
		for {
			var in struct {
				Type    protocol.EnvelopeType
				Payload struct {
					Type, RequestID string
					Data            json.RawMessage
				}
			}
			select {
			case f := <-tr.writeCh:
				if err := json.Unmarshal(f.data, &in); err != nil {
					t.Error(err)
					return
				}
			case <-tr.closed:
				return
			}
			if in.Type == protocol.EnvelopeHello {
				send(protocol.EnvelopeStatus, protocol.ServerInfoPayload{Status: "server_info", ServerID: "srv", ProtocolVersion: protocol.ProtocolVersion, MinProtocolVersion: protocol.MinProtocolVersion})
				continue
			}
			asked(in.Payload.Type, in.Payload.Data)
			for i, sm := range replies[in.Payload.Type] {
				if sm.Type == "" {
					_ = tr.Close(websocket.StatusGoingAway, "")
					return
				}
				if i == 0 {
					sm.RequestID = in.Payload.RequestID
				}
				send(protocol.EnvelopeSession, sm)
			}
		}
	}()
	cl := New(Options{Dialer: func(context.Context) (relay.Transport, error) { return tr, nil }}, handlers)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cl.Close() })
	return cl
}

func sessionReply(t *testing.T, msgType string, data any) protocol.SessionMessage {
	t.Helper()
	raw, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	return protocol.SessionMessage{Type: msgType, Data: raw}
}

// A connection can end right after the daemon's answer to hello. Connect then fails or OnDisconnect runs, because a caller that hears neither never dials again.
func TestConnectionThatEndsWhileConnectingIsReported(t *testing.T) {
	info, _ := json.Marshal(protocol.ServerInfoPayload{Status: "server_info", ServerID: "srv", ProtocolVersion: protocol.ProtocolVersion, MinProtocolVersion: protocol.MinProtocolVersion})
	frame, _ := json.Marshal(protocol.Envelope{Type: protocol.EnvelopeStatus, Payload: info})
	for i := range 5000 {
		tr := &endingTransport{benchMemTransport: newBenchMemTransport(4), answer: frame}
		lost := make(chan struct{})
		cl := New(Options{Dialer: func(context.Context) (relay.Transport, error) { return tr, nil }}, EventHandlers{OnDisconnect: func(error) { close(lost) }})
		if err := cl.Connect(t.Context()); err == nil {
			select {
			case <-lost:
			case <-time.After(5 * time.Second):
				t.Fatalf("attempt %d: the client counts as connected (%v) and nobody was told that the connection ended", i, cl.Connected())
			}
		}
		_ = cl.Close()
	}
}

// endingTransport reads one frame and then the end of the connection.
type endingTransport struct {
	*benchMemTransport
	answer []byte
}

func (e *endingTransport) Read(context.Context) (websocket.MessageType, []byte, error) {
	if e.answer == nil {
		return 0, nil, io.EOF
	}
	raw := e.answer
	e.answer = nil
	return websocket.MessageText, raw, nil
}

func TestDictationEndsWithTheConnection(t *testing.T) {
	cl := scriptedDaemon(t, EventHandlers{}, map[string][]protocol.SessionMessage{
		protocol.MsgDictationStartReq: {sessionReply(t, protocol.MsgDictationStartResp, struct{}{})},
		protocol.MsgDictationFinishReq: {
			sessionReply(t, protocol.MsgDictationFinishResp, protocol.DictationFinishResponse{TimeoutMs: 60_000}),
			{},
		},
	})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ds, err := cl.StartDictationStream(ctx, DictationStreamOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ds.Finish(ctx); err == nil || errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("finish on a lost connection = %v, want the loss at once", err)
	}
}

// What the daemon starts after its caller stopped waiting would run on without anybody who could stop it.
func TestAStartNobodyWaitsForIsUndone(t *testing.T) {
	for _, tc := range []struct {
		name, start, stop string
		reply             protocol.SessionMessage
		run               func(*Client, context.Context) error
		want              func(stop json.RawMessage) bool
	}{
		{"route", protocol.MsgHubRouteOpenReq, protocol.MsgHubRouteCloseReq,
			sessionReply(t, protocol.MsgHubRouteOpenResp, protocol.HostRouteOpenResponse{RouteID: "route-1"}),
			func(cl *Client, ctx context.Context) error { _, err := cl.OpenRoute(ctx, "host"); return err },
			func(stop json.RawMessage) bool {
				var req protocol.HostRouteCloseRequest
				return json.Unmarshal(stop, &req) == nil && req.RouteID == "route-1"
			}},
		{"remote desktop", protocol.MsgRemoteDesktopStartReq, protocol.MsgRemoteDesktopStopReq,
			sessionReply(t, protocol.MsgRemoteDesktopStartResp, protocol.RemoteDesktopStartResponse{}),
			func(cl *Client, ctx context.Context) error {
				_, err := cl.StartRemoteDesktop(ctx, protocol.RemoteDesktopStartRequest{})
				return err
			},
			func(stop json.RawMessage) bool {
				var req protocol.RemoteDesktopStopRequest
				return json.Unmarshal(stop, &req) == nil && req.StreamID != 0 && !req.All
			}},
		{"dictation", protocol.MsgDictationStartReq, protocol.MsgDictationCancel,
			sessionReply(t, protocol.MsgDictationStartResp, protocol.DictationStartResponse{}),
			func(cl *Client, ctx context.Context) error {
				_, err := cl.StartDictationStream(ctx, DictationStreamOptions{Site: protocol.SpeechSiteCall})
				return err
			},
			func(stop json.RawMessage) bool {
				var msg protocol.DictationCancelMessage
				return json.Unmarshal(stop, &msg) == nil && msg.DictationID != ""
			}},
	} {
		for _, timeout := range []time.Duration{0, time.Minute} {
			ctx, cancel := context.WithCancel(t.Context())
			if timeout > 0 {
				ctx, cancel = context.WithTimeout(t.Context(), timeout)
			}
			returned, stopped := make(chan error, 1), make(chan json.RawMessage, 1)
			cl := askedDaemon(t, EventHandlers{}, map[string][]protocol.SessionMessage{
				tc.start: {tc.reply},
				tc.stop:  {{Type: "stopped"}},
			}, func(msgType string, data json.RawMessage) {
				switch msgType {
				case tc.start:
					cancel()
					if err := <-returned; !errors.Is(err, context.Canceled) {
						t.Errorf("%s: a cancelled start = %v", tc.name, err)
					}
				case tc.stop:
					stopped <- data
				}
			})
			returned <- tc.run(cl, ctx)
			select {
			case data := <-stopped:
				if !tc.want(data) {
					t.Errorf("%s: stopped %s", tc.name, data)
				}
			case <-time.After(3 * time.Second):
				t.Errorf("%s: it runs on after the caller stopped waiting", tc.name)
			}
			cancel()
		}
	}
}

// A host that hangs up right behind its last frame, such as the reason for a refusal, must not take the frame with it.
func TestRouteDeliversItsLastFrameBeforeItsEnd(t *testing.T) {
	for i := range 200_000 {
		rt := &RouteTransport{in: make(chan routeFrame, 1), done: make(chan struct{})}
		go func() {
			rt.in <- routeFrame{typ: websocket.MessageText, data: []byte("last")}
			rt.fail(io.EOF)
		}()
		if _, got, err := rt.Read(t.Context()); err != nil || string(got) != "last" {
			t.Fatalf("attempt %d: read %q, %v", i, got, err)
		}
	}
}

// A caller of a net.Conn may set, move or clear a deadline while a Read or Write waits, and the waiting one goes by it.
func TestTunnelDeadlineAppliesToAWaitingCall(t *testing.T) {
	for _, call := range []struct {
		name string
		run  func(*TunnelConn) error
		set  func(*TunnelConn, time.Time) error
	}{
		{"read", func(s *TunnelConn) error { _, err := s.Read(make([]byte, 1)); return err }, (*TunnelConn).SetReadDeadline},
		{"write", func(s *TunnelConn) error { _, err := s.Write([]byte("x")); return err }, (*TunnelConn).SetWriteDeadline},
	} {
		start := func(deadline time.Time) (*TunnelConn, chan error) {
			nt, _ := newTunnelPeer(t)
			// Without credit a write waits.
			s := &TunnelConn{nt: nt, id: 1, opened: true}
			_ = call.set(s, deadline)
			done := make(chan error, 1)
			go func() { done <- call.run(s) }()
			for waiting := false; !waiting; time.Sleep(time.Millisecond) {
				nt.mu.Lock()
				waiting = nt.waiters > 0
				nt.mu.Unlock()
			}
			return s, done
		}
		ends := func(what string, done chan error) {
			select {
			case err := <-done:
				if !errors.Is(err, os.ErrDeadlineExceeded) {
					t.Errorf("%s: %s = %v", call.name, what, err)
				}
			case <-time.After(3 * time.Second):
				t.Errorf("%s: %s does not end it", call.name, what)
			}
		}
		s, done := start(time.Time{})
		_ = call.set(s, time.Now())
		ends("a deadline that is set", done)

		s, done = start(time.Now().Add(time.Hour))
		_ = call.set(s, time.Now().Add(20*time.Millisecond))
		ends("a deadline that is moved up", done)

		s, done = start(time.Now().Add(200 * time.Millisecond))
		_ = call.set(s, time.Now().Add(time.Hour))
		select {
		case err := <-done:
			t.Errorf("%s: it ended at a deadline that was put off: %v", call.name, err)
		case <-time.After(500 * time.Millisecond):
		}
		_ = call.set(s, time.Now())
		ends("a deadline that is set again", done)
	}
}

// The host may hang up right behind the reply that opens the route.
func TestRouteThatEndsBehindItsReply(t *testing.T) {
	const id = "route-1"
	for range 500 {
		cl := scriptedDaemon(t, EventHandlers{}, map[string][]protocol.SessionMessage{
			protocol.MsgHubRouteOpenReq: {
				sessionReply(t, protocol.MsgHubRouteOpenResp, protocol.HostRouteOpenResponse{RouteID: id}),
				sessionReply(t, protocol.MsgHubRouteFrame, protocol.HostRouteFrame{RouteID: id, Text: "first"}),
				sessionReply(t, protocol.MsgHubRouteClosed, protocol.HostRouteCloseRequest{RouteID: id, Reason: "host went away"}),
			},
		})
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		rt, err := cl.OpenRoute(ctx, "host")
		if err != nil {
			t.Fatal(err)
		}
		if _, got, err := rt.Read(ctx); err != nil || string(got) != "first" {
			t.Fatalf("first frame = %q, %v", got, err)
		}
		if _, _, err := rt.Read(ctx); err == nil || err.Error() != "host went away" {
			t.Fatalf("after the host hung up: %v", err)
		}
		cancel()
		_ = cl.Close()
	}
}
