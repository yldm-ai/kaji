//go:build !js

package relay

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestNoiseNKOverWebSocket(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	kp, err := GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}

	daemonReady := make(chan *SecureTransport, 1)
	daemonErr := make(chan error, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			daemonErr <- err
			return
		}
		st, err := HandshakeServer(ctx, conn, kp)
		if err != nil {
			daemonErr <- err
			return
		}
		daemonReady <- st
		<-ctx.Done()
	}))
	defer srv.Close()
	defer cancel()

	cConn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer cConn.CloseNow()

	cTransport, err := HandshakeClient(ctx, cConn, kp.PublicKey)
	if err != nil {
		t.Fatalf("client Noise NK handshake failed: %v", err)
	}

	var dTransport *SecureTransport
	select {
	case dTransport = <-daemonReady:
	case herr := <-daemonErr:
		t.Fatalf("daemon Noise NK handshake failed: %v", herr)
	case <-ctx.Done():
		t.Fatal("timed out waiting for daemon handshake")
	}

	const secretMsg = "super-secret-kaji-e2ee-payload"
	if err := cTransport.Write(ctx, websocket.MessageText, []byte(secretMsg)); err != nil {
		t.Fatalf("client write: %v", err)
	}
	mt, got, err := dTransport.Read(ctx)
	if err != nil {
		t.Fatalf("daemon read: %v", err)
	}
	if mt != websocket.MessageText || string(got) != secretMsg {
		t.Fatalf("unexpected decrypted message: mt=%v got=%q", mt, string(got))
	}

	const replyMsg = "daemon-e2ee-ack"
	if err := dTransport.Write(ctx, websocket.MessageText, []byte(replyMsg)); err != nil {
		t.Fatalf("daemon write: %v", err)
	}
	mt, gotReply, err := cTransport.Read(ctx)
	if err != nil {
		t.Fatalf("client read: %v", err)
	}
	if mt != websocket.MessageText || string(gotReply) != replyMsg {
		t.Fatalf("unexpected decrypted reply: mt=%v got=%q", mt, string(gotReply))
	}
}

// A message says its length first. One that goes past it is refused when it does.
func TestSecureReadStopsAtTheAnnouncedLength(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	kp, err := GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	read := make(chan error, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			read <- err
			return
		}
		defer conn.CloseNow()
		st, err := HandshakeServer(ctx, conn, kp)
		if err == nil {
			_, _, err = st.Read(ctx)
		}
		read <- err
	}))
	defer srv.Close()
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	peer, err := HandshakeClient(ctx, conn, kp.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	for _, flags := range []byte{recordFlagFirst, 0} {
		sealed, _, err := peer.ch.sealRecordInPlace(nil, FrameBinary, flags, 10, []byte("ten bytes!"))
		if err != nil {
			t.Fatal(err)
		}
		if err := conn.Write(ctx, websocket.MessageBinary, sealed); err != nil {
			t.Fatal(err)
		}
	}
	if err := <-read; err == nil || !strings.Contains(err.Error(), "length mismatch") {
		t.Fatalf("Read = %v, want a length mismatch", err)
	}
}

// A large frame reports its pieces while it arrives, over either transport.
func TestReadReportsAFrameWhileItArrives(t *testing.T) {
	kp, err := GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	want := bytes.Repeat([]byte("kaji"), 50*1024)
	for name, c := range map[string]struct {
		server, client func(context.Context, *websocket.Conn) (Transport, error)
	}{
		"plain": {
			func(_ context.Context, conn *websocket.Conn) (Transport, error) { return RawTransport{conn}, nil },
			func(_ context.Context, conn *websocket.Conn) (Transport, error) { return RawTransport{conn}, nil },
		},
		"encrypted": {
			func(ctx context.Context, conn *websocket.Conn) (Transport, error) {
				return HandshakeServer(ctx, conn, kp)
			},
			func(ctx context.Context, conn *websocket.Conn) (Transport, error) {
				return HandshakeClient(ctx, conn, kp.PublicKey)
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				conn, err := websocket.Accept(w, r, nil)
				if err != nil {
					return
				}
				defer conn.CloseNow()
				if transport, err := c.server(ctx, conn); err == nil {
					_ = transport.Write(ctx, websocket.MessageBinary, want)
				}
				<-r.Context().Done()
			}))
			defer srv.Close()
			conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http"), nil)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.CloseNow()
			conn.SetReadLimit(-1)
			transport, err := c.client(ctx, conn)
			if err != nil {
				t.Fatal(err)
			}
			pieces := 0
			_, got, err := transport.Read(WithReadProgress(ctx, func() { pieces++ }))
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("read %d bytes, want %d", len(got), len(want))
			}
			if least := len(want) / (16 * 1024); pieces < least {
				t.Fatalf("a frame of %d bytes reported %d pieces, want at least %d", len(want), pieces, least)
			}
		})
	}
}

func TestSecureTransportContextCancel(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	kp, err := GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		if _, err := HandshakeServer(ctx, conn, kp); err != nil {
			return
		}
		<-r.Context().Done()
	}))
	defer srv.Close()

	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()

	st, err := HandshakeClient(ctx, conn, kp.PublicKey)
	if err != nil {
		t.Fatal(err)
	}

	preCanceled, preCancel := context.WithCancel(ctx)
	preCancel()
	if err := st.Write(preCanceled, websocket.MessageText, []byte("skip")); err != context.Canceled {
		t.Fatalf("Write(canceled) = %v, want context.Canceled", err)
	}
	if _, _, err := st.Read(preCanceled); err != context.Canceled {
		t.Fatalf("Read(canceled) = %v, want context.Canceled", err)
	}

	readCtx, readCancel := context.WithCancel(ctx)
	go func() {
		time.Sleep(20 * time.Millisecond)
		readCancel()
	}()
	if _, _, err := st.Read(readCtx); err != context.Canceled {
		t.Fatalf("Read(in-flight cancel) = %v, want context.Canceled", err)
	}
}

func TestSecureTransportCachedCancelWatchDoesNotCloseAfterReturn(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	kp, err := GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	serverDone := make(chan error, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			serverDone <- err
			return
		}
		defer conn.CloseNow()
		st, err := HandshakeServer(ctx, conn, kp)
		if err != nil {
			serverDone <- err
			return
		}
		defer st.Close(websocket.StatusNormalClosure, "")
		for range 3 {
			mt, msg, err := st.Read(ctx)
			if err != nil {
				serverDone <- err
				return
			}
			if err := st.Write(ctx, mt, msg); err != nil {
				serverDone <- err
				return
			}
		}
		serverDone <- nil
	}))
	defer srv.Close()

	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	st, err := HandshakeClient(ctx, conn, kp.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close(websocket.StatusNormalClosure, "")

	// Per-call context canceled AFTER Write/Read returns must NOT close the underlying connection.
	callCtx1, callCancel1 := context.WithCancel(ctx)
	if err := st.Write(callCtx1, websocket.MessageText, []byte("one")); err != nil {
		t.Fatalf("write 1: %v", err)
	}
	if _, got, err := st.Read(callCtx1); err != nil || string(got) != "one" {
		t.Fatalf("read 1: %q %v", got, err)
	}
	callCancel1()
	time.Sleep(10 * time.Millisecond)

	// Subsequent calls with a fresh context and repeated calls with the same context must succeed.
	callCtx2, callCancel2 := context.WithCancel(ctx)
	defer callCancel2()
	for _, msg := range []string{"two", "three"} {
		if err := st.Write(callCtx2, websocket.MessageText, []byte(msg)); err != nil {
			t.Fatalf("write %s: %v", msg, err)
		}
		if _, got, err := st.Read(callCtx2); err != nil || string(got) != msg {
			t.Fatalf("read %s: %q %v", msg, got, err)
		}
	}
	if err := <-serverDone; err != nil {
		t.Fatalf("server: %v", err)
	}
}
