//go:build !js

package server

import (
	"context"
	"encoding/binary"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
)

// A message that goes past the length it announced ends the connection.
func TestMessagePastItsLengthEndsTheConnection(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	d := startTestDaemon(t, t.TempDir())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		d.handleNoiseWS(w, r, connMeta{transport: protocol.SessionTransportTailscale, remoteAddr: r.RemoteAddr})
	}))
	defer srv.Close()
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()

	hs := relay.NewNoiseNKInitiator(d.cfgMgr.KeyPair().PublicKey, nil)
	hello, err := hs.WriteMessage(nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := conn.Write(ctx, websocket.MessageBinary, hello); err != nil {
		t.Fatal(err)
	}
	_, answer, err := conn.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := hs.ReadMessage(answer); err != nil {
		t.Fatal(err)
	}
	send, recv, err := hs.Split()
	if err != nil {
		t.Fatal(err)
	}
	ch := relay.NewNoiseSecureChannel(send, recv)

	// Both chunks belong to one message of 10 bytes, and neither is marked as its last.
	const first = 0x01
	for _, flags := range []byte{first, 0} {
		record := binary.BigEndian.AppendUint32([]byte{flags}, 10)
		sealed, err := ch.Seal(relay.FrameText, append(record, "ten bytes!"...))
		if err != nil {
			t.Fatal(err)
		}
		if err := conn.Write(ctx, websocket.MessageBinary, sealed); err != nil {
			t.Fatal(err)
		}
	}
	for err == nil {
		_, _, err = conn.Read(ctx)
	}
	if errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil {
		t.Fatal("the daemon still waits for the rest of a message that is already too long")
	}
}
