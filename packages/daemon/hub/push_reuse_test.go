package hub

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A webhook that answers before it read the whole push must not get what goes to another device.
func TestAPushHoldsOnlyItsOwnDevice(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	var mu sync.Mutex
	var wrong []string
	var served sync.WaitGroup
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			served.Go(func() {
				defer conn.Close()
				br := bufio.NewReader(conn)
				req, err := http.ReadRequest(br)
				if err != nil {
					return
				}
				own := "device-" + strings.TrimPrefix(req.URL.Path, "/") + "-token"
				_, _ = io.WriteString(conn, "HTTP/1.1 200 OK\r\nContent-Length: 0\r\n\r\n")
				time.Sleep(5 * time.Millisecond)
				_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
				body, _ := io.ReadAll(req.Body)
				rest := strings.ReplaceAll(string(body), own, "")
				if i := strings.Index(rest, "device-"); i >= 0 {
					mu.Lock()
					wrong = append(wrong, own+" got "+rest[i:min(len(rest), i+16)])
					mu.Unlock()
				}
			})
		}
	}()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	m := NewManager(st)
	for i := range 60 {
		if _, err := m.RegisterPushDevice(protocol.PushDevice{Token: fmt.Sprintf("device-%d-token", i), EndpointURL: fmt.Sprintf("http://%s/%d", ln.Addr(), i)}); err != nil {
			t.Fatal(err)
		}
	}
	for range 3 {
		if _, err := m.SendPushNotification(context.Background(), "Done", strings.Repeat("text ", 1<<20), nil); err != nil {
			t.Fatal(err)
		}
	}
	served.Wait()
	if len(wrong) > 0 {
		t.Errorf("%d pushes held the token of another device, such as %s", len(wrong), wrong[0])
	}
}
