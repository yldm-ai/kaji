//go:build !js

package nettunnel

import (
	"context"
	"fmt"
	"io"
	"net"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// creditPeer is the client's end of a tunnel whose session a test watches.
type creditPeer struct {
	t      *testing.T
	ctx    context.Context
	client *memTransport
}

func (p creditPeer) send(f protocol.NetTunnelFrame) {
	p.t.Helper()
	raw, err := protocol.EncodeNetTunnelFrame(f)
	if err != nil {
		p.t.Fatal(err)
	}
	if err := p.client.Write(p.ctx, websocket.MessageBinary, raw); err != nil {
		p.t.Fatal(err)
	}
}

// next returns the session's next frame that match accepts.
func (p creditPeer) next(what string, match func(protocol.NetTunnelFrame) bool) {
	p.t.Helper()
	for {
		_, raw, err := p.client.Read(p.ctx)
		if err != nil {
			p.t.Fatalf("the daemon sent no %s: %v", what, err)
		}
		f, err := protocol.DecodeNetTunnelFrame(raw)
		if err != nil {
			p.t.Fatal(err)
		}
		if match(f) {
			return
		}
	}
}

func (p creditPeer) wantCredit() {
	p.t.Helper()
	got := 0
	p.next("credit for the connection", func(f protocol.NetTunnelFrame) bool {
		if f.Type == protocol.NetTunnelWindowUpdate && f.StreamID == 0 {
			got += int(f.Window)
		}
		return got >= connWindowUpdateThreshold
	})
}

// upload is enough data for one update of the window.
func upload(id uint32) (frames []protocol.NetTunnelFrame) {
	chunk := make([]byte, protocol.NetTunnelMaxDataPayload)
	for sent := 0; sent < connWindowUpdateThreshold; sent += len(chunk) {
		frames = append(frames, protocol.NetTunnelFrame{Type: protocol.NetTunnelData, StreamID: id, Data: chunk})
	}
	return frames
}

// All streams of a tunnel share one window, so what the client sent to a connection that ended must be given back to it, or uploads stop after enough of them were cut off.
func TestSessionCreditsDataNobodyTakes(t *testing.T) {
	serve := func(t *testing.T) creditPeer {
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		t.Cleanup(cancel)
		svc := NewService(Options{})
		t.Cleanup(svc.Close)
		client, server := newMemTransportPair()
		t.Cleanup(func() { _ = client.Close(websocket.StatusNormalClosure, "") })
		go svc.Serve(ctx, server, "test")
		return creditPeer{t, ctx, client}
	}
	t.Run("after the daemon closed the stream", func(t *testing.T) {
		p := serve(t)
		for _, f := range upload(1) {
			p.send(f)
		}
		p.wantCredit()
	})
	t.Run("after the client ended its side", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer ln.Close()
		p := serve(t)
		p.send(protocol.NetTunnelFrame{Type: protocol.NetTunnelOpen, StreamID: 3, Host: "127.0.0.1", Port: uint16(ln.Addr().(*net.TCPAddr).Port)})
		p.next("opened", func(f protocol.NetTunnelFrame) bool { return f.Type == protocol.NetTunnelOpened })
		p.send(protocol.NetTunnelFrame{Type: protocol.NetTunnelHalfClose, StreamID: 3})
		for _, f := range upload(3) {
			p.send(f)
		}
		p.wantCredit()
	})
	t.Run("queued when the connection failed", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		client, server := newMemTransportPair()
		st := &stream{id: 5, conn: failingConn{}, recvAvail: protocol.NetTunnelInitialStreamWindow, inWake: make(chan struct{}, 1)}
		s := newSession(ctx, Options{}, server, "test")
		s.streams[st.id] = st
		for _, f := range upload(st.id) {
			s.handle(f)
		}
		s.pumpIn(st)
		creditPeer{t, ctx, client}.wantCredit()
	})
}

// A browser keeps many connections open over which it sent little. What the daemon wrote out of these has to come back to the shared window before they end, or together they hold all of it and every upload stops.
func TestSessionCreditsStreamsThatStayOpen(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				_, _ = io.Copy(io.Discard, conn)
			}()
		}
	}()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	svc := NewService(Options{})
	defer svc.Close()
	client, server := newMemTransportPair()
	defer client.Close(websocket.StatusNormalClosure, "")
	go svc.Serve(ctx, server, "test")
	p := creditPeer{t, ctx, client}

	request := make([]byte, 31<<10)
	window := protocol.NetTunnelInitialConnWindow
	credited := func(f protocol.NetTunnelFrame) {
		if f.Type == protocol.NetTunnelWindowUpdate && f.StreamID == 0 {
			window += int(f.Window)
		}
	}
	for id := uint32(1); id <= protocol.NetTunnelMaxConcurrentStreams; id++ {
		p.send(protocol.NetTunnelFrame{Type: protocol.NetTunnelOpen, StreamID: id, Host: "127.0.0.1", Port: uint16(ln.Addr().(*net.TCPAddr).Port)})
		p.next("opened", func(f protocol.NetTunnelFrame) bool {
			credited(f)
			return f.Type == protocol.NetTunnelOpened && f.StreamID == id
		})
		if window < len(request) {
			p.next(fmt.Sprintf("credit for the request of stream %d", id), func(f protocol.NetTunnelFrame) bool {
				credited(f)
				return window >= len(request)
			})
		}
		p.send(protocol.NetTunnelFrame{Type: protocol.NetTunnelData, StreamID: id, Data: request})
		window -= len(request)
	}
}

// failingConn is a connection whose other side is gone.
type failingConn struct{ net.Conn }

func (failingConn) Write([]byte) (int, error) { return 0, net.ErrClosed }
func (failingConn) Close() error              { return nil }
