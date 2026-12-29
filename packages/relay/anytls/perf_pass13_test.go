//go:build !js

package anytls

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"net"
	"testing"
)

// TestPass13StreamPipeWriteFromConcurrentClose exercises writeFrom while the reader closes mid-stream
// to verify framing synchronization and race-free pooled buffer release under -race.
func TestPass13StreamPipeWriteFromConcurrentClose(t *testing.T) {
	pad, err := parsePadding(initialPadding)
	if err != nil {
		t.Fatal(err)
	}
	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()
	defer serverConn.Close()

	payload := bytes.Repeat([]byte("Z"), 16*1024-headerSize)
	serverDone := make(chan struct{})
	go func() {
		defer close(serverDone)
		authHead := make([]byte, 34)
		if _, err := io.ReadFull(serverConn, authHead); err != nil {
			return
		}
		fill := binary.BigEndian.Uint16(authHead[32:34])
		if fill > 0 {
			_, _ = io.CopyN(io.Discard, serverConn, int64(fill))
		}
		var hdr [headerSize]byte
		buf := make([]byte, maxPayload)
		for {
			if _, err := io.ReadFull(serverConn, hdr[:]); err != nil {
				return
			}
			id := binary.BigEndian.Uint32(hdr[1:5])
			n := binary.BigEndian.Uint16(hdr[5:7])
			if _, err := io.ReadFull(serverConn, buf[:n]); err != nil {
				return
			}
			if hdr[0] == cmdSYN {
				go func(streamID uint32) {
					var reply []byte
					reply = appendFrame(reply, cmdServerSettings, 0, []byte("v=2\n"))
					reply = appendFrame(reply, cmdSYNACK, streamID, nil)
					if _, err := serverConn.Write(reply); err != nil {
						return
					}
					frame := appendFrame(nil, cmdPSH, streamID, payload)
					for range 40 {
						if _, err := serverConn.Write(frame); err != nil {
							return
						}
					}
				}(id)
			}
		}
	}()

	s, err := newSession(clientConn, "pw", pad, 1, func(*session) {}, func(*padding) {})
	if err != nil {
		t.Fatal(err)
	}
	st, err := s.open(context.Background(), "127.0.0.1:6767")
	if err != nil {
		t.Fatal(err)
	}
	// Read one small chunk and close immediately while the server continues streaming frames.
	tmp := make([]byte, 512)
	n, err := st.Read(tmp)
	if err != nil || n == 0 {
		t.Fatalf("initial Read = (%d, %v)", n, err)
	}
	_ = st.Close()
	_ = clientConn.Close()
	<-serverDone
}
