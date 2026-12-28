//go:build !js

package anytls

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"testing"
	"time"
)

func BenchmarkPass11AnyTLSSession_ReadThroughput_256KB(b *testing.B) {
	pad, err := parsePadding(initialPadding)
	if err != nil {
		b.Fatal(err)
	}
	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()
	defer serverConn.Close()

	const msgSize = 256 * 1024
	const chunkSize = 16*1024 - headerSize
	var framed []byte
	src := bytes.Repeat([]byte("A"), msgSize)
	for off := 0; off < len(src); off += chunkSize {
		end := min(off+chunkSize, len(src))
		framed = appendFrame(framed, cmdPSH, 1, src[off:end])
	}

	serverDone := make(chan struct{})
	go func() {
		defer close(serverDone)
		authHead := make([]byte, 34)
		if _, err := io.ReadFull(serverConn, authHead); err != nil {
			return
		}
		fill := binary.BigEndian.Uint16(authHead[32:34])
		if fill > 0 {
			if _, err := io.CopyN(io.Discard, serverConn, int64(fill)); err != nil {
				return
			}
		}
		var hdr [headerSize]byte
		buf := make([]byte, maxPayload)
		sentAck := false
		for {
			if _, err := io.ReadFull(serverConn, hdr[:]); err != nil {
				return
			}
			id := binary.BigEndian.Uint32(hdr[1:5])
			n := binary.BigEndian.Uint16(hdr[5:7])
			if _, err := io.ReadFull(serverConn, buf[:n]); err != nil {
				return
			}
			if hdr[0] == cmdSYN && !sentAck {
				sentAck = true
				go func(streamID uint32) {
					var reply []byte
					reply = appendFrame(reply, cmdServerSettings, 0, []byte("v=2\n"))
					reply = appendFrame(reply, cmdSYNACK, streamID, nil)
					if _, err := serverConn.Write(reply); err != nil {
						return
					}
					for {
						if _, err := serverConn.Write(framed); err != nil {
							return
						}
					}
				}(id)
			}
		}
	}()

	s, err := newSession(clientConn, "bench-password", pad, 1, func(*session) {}, func(*padding) {})
	if err != nil {
		b.Fatal(err)
	}
	st, err := s.open(context.Background(), "127.0.0.1:6767")
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()

	dst := make([]byte, 4*1024)
	b.SetBytes(msgSize)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		rem := msgSize
		for rem > 0 {
			n, err := st.Read(dst[:min(len(dst), rem)])
			if err != nil {
				b.Fatal(err)
			}
			rem -= n
		}
	}
	b.StopTimer()
	_ = clientConn.Close()
	<-serverDone
}

func TestPass11AnyTLSStreamPipeSemantics(t *testing.T) {
	pad, err := parsePadding(initialPadding)
	if err != nil {
		t.Fatal(err)
	}
	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()
	defer serverConn.Close()

	want := bytes.Repeat([]byte("hello-anytls-ring-"), 12000) // ~216 KiB > 128 KiB ring to exercise wrap & backpressure
	serverDone := make(chan struct{})
	go func() {
		defer close(serverDone)
		authHead := make([]byte, 34)
		if _, err := io.ReadFull(serverConn, authHead); err != nil {
			return
		}
		fill := binary.BigEndian.Uint16(authHead[32:34])
		if fill > 0 {
			if _, err := io.CopyN(io.Discard, serverConn, int64(fill)); err != nil {
				return
			}
		}
		var hdr [headerSize]byte
		buf := make([]byte, maxPayload)
		sent := false
		for {
			if _, err := io.ReadFull(serverConn, hdr[:]); err != nil {
				return
			}
			id := binary.BigEndian.Uint32(hdr[1:5])
			n := binary.BigEndian.Uint16(hdr[5:7])
			if _, err := io.ReadFull(serverConn, buf[:n]); err != nil {
				return
			}
			if hdr[0] == cmdSYN && !sent {
				sent = true
				go func(streamID uint32) {
					var reply []byte
					reply = appendFrame(reply, cmdServerSettings, 0, []byte("v=2\n"))
					reply = appendFrame(reply, cmdSYNACK, streamID, nil)
					if _, err := serverConn.Write(reply); err != nil {
						return
					}
					const chunk = 16*1024 - headerSize
					for off := 0; off < len(want); off += chunk {
						end := min(off+chunk, len(want))
						frame := appendFrame(nil, cmdPSH, streamID, want[off:end])
						if _, err := serverConn.Write(frame); err != nil {
							return
						}
					}
					fin := appendFrame(nil, cmdFIN, streamID, nil)
					_, _ = serverConn.Write(fin)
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
	defer st.Close()

	// Past deadline should fail immediately without consuming buffered data.
	_ = st.SetReadDeadline(time.Now().Add(-time.Second))
	var ne net.Error
	if n, err := st.Read(make([]byte, 16)); n != 0 || !errors.As(err, &ne) || !ne.Timeout() {
		t.Fatalf("past deadline: n=%d err=%v", n, err)
	}
	_ = st.SetReadDeadline(time.Time{})

	var got bytes.Buffer
	tmp := make([]byte, 3333) // odd read size to stress ring wraparound
	for {
		n, rerr := st.Read(tmp)
		if n > 0 {
			got.Write(tmp[:n])
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			t.Fatalf("read failed: %v", rerr)
		}
	}
	if !bytes.Equal(got.Bytes(), want) {
		t.Fatalf("data mismatch: got %d bytes, want %d bytes", got.Len(), len(want))
	}
	_ = clientConn.Close()
	<-serverDone
}
