//go:build !js

package hub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
)

// A computer that takes connections and says nothing is busy, for a while; one that takes none or refuses the link is away.
func TestABusyHostIsNotAway(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	gone, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_ = gone.Close()
	up, down := "ws://"+ln.Addr().String()+"/ws", "ws://"+gone.Addr().String()+"/ws"
	for _, tc := range []struct {
		name, url string
		err       error
		since     time.Duration
		want      string
	}{
		{"silent", up, fmt.Errorf("connection lost: %w", client.ErrSilent), 0, LinkBusy},
		{"no answer in time", up, fmt.Errorf("dial: %w", context.DeadlineExceeded), time.Minute, LinkBusy},
		{"for too long", up, client.ErrSilent, linkBusyLimit, LinkOffline},
		{"refused", up, errors.New("unauthorized"), 0, LinkOffline},
		{"nobody there", down, client.ErrSilent, 0, LinkOffline},
	} {
		l := &hostLink{cfg: protocol.ConnectedHost{ID: "h", URL: tc.url}, settled: make(chan struct{})}
		if tc.since > 0 {
			l.busySince = time.Now().Add(-tc.since)
		}
		busy := l.lost(t.Context(), tc.err)
		if l.status != tc.want || busy != (tc.want == LinkBusy) || l.err == "" {
			t.Errorf("%s: %s (%s), want %s", tc.name, l.status, l.err, tc.want)
		}
	}
}

// An attempt ends by its own deadline, whose error names neither the address nor what happened.
func TestAHostThatLetsTheTimeRunOutSaysWhyInPlainWords(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	gone, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_ = gone.Close()
	late := fmt.Errorf("dial: failed to WebSocket dial: %w", context.DeadlineExceeded)
	for _, tc := range []struct {
		name, url string
		since     time.Duration
		want      string
	}{
		{"nobody there", "ws://" + gone.Addr().String() + "/ws", 0, "nothing answers at " + gone.Addr().String()},
		{"on, but silent for too long", "ws://" + ln.Addr().String() + "/ws", linkBusyLimit, busyMessage},
		{"over ssh", "ssh://nobody@" + gone.Addr().String(), 0, late.Error()},
	} {
		l := &hostLink{cfg: protocol.ConnectedHost{ID: "h", URL: tc.url}, settled: make(chan struct{})}
		if tc.since > 0 {
			l.busySince = time.Now().Add(-tc.since)
		}
		if l.lost(t.Context(), late); l.status != LinkOffline || l.err != tc.want {
			t.Errorf("%s: %s (%s), want %s", tc.name, l.status, l.err, tc.want)
		}
	}
}

// While a host that never answers is tried again, its status still says why the last attempt failed.
func TestALinkThatIsTriedAgainSaysWhy(t *testing.T) {
	l := &hostLink{cfg: protocol.ConnectedHost{ID: "h", URL: "nonsense"}, settled: make(chan struct{})}
	l.lost(t.Context(), errors.New("no answer in time"))
	l.again()
	m := &LinkManager{links: map[string]*hostLink{"h": l}}
	if h := m.Overlay([]protocol.ConnectedHost{{ID: "h"}})[0]; h.Status != LinkConnecting || h.Error != "no answer in time" {
		t.Errorf("status %q, error %q", h.Status, h.Error)
	}
}

func TestControlReportKeepsAHostOnlineAfterItsLocalDialFails(t *testing.T) {
	l := &hostLink{
		cfg:      protocol.ConnectedHost{ID: "control", ServerID: "control"},
		serverID: "control",
		status:   LinkOffline,
		settled:  make(chan struct{}),
	}
	m := &LinkManager{
		links:    map[string]*hostLink{"control": l},
		reported: map[string]protocol.FleetMember{"control": {ServerID: "control", Online: true, Version: "1.2.3"}},
	}

	h := m.Overlay([]protocol.ConnectedHost{{ID: "control", ServerID: "control", Status: LinkOffline}})[0]
	if h.Status != LinkOnline || h.Version != "1.2.3" {
		t.Fatalf("host after the control report: %+v, want online at version 1.2.3", h)
	}
}

// A control computer that was installed again is refused, because another daemon answers at its address. Its last report must neither hide that nor stand for the other hosts any longer.
func TestARefusedControlComputerIsNotOnline(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		if _, _, err := conn.Read(r.Context()); err != nil {
			return
		}
		info, _ := json.Marshal(protocol.ServerInfoPayload{Status: "server_info", ServerID: "installed-again", Version: "1.2.3", ProtocolVersion: protocol.ProtocolVersion})
		b, _ := json.Marshal(protocol.Envelope{Type: protocol.EnvelopeStatus, Payload: info})
		_ = conn.Write(r.Context(), websocket.MessageText, b)
		_, _, _ = conn.Read(r.Context())
	}))
	t.Cleanup(srv.Close)
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	control, err := st.SaveConnectedHost(protocol.ConnectedHost{ID: "control", Name: "studio", ServerID: "control", URL: "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws"})
	if err != nil {
		t.Fatal(err)
	}
	m := NewLinkManager(st, "local", nil)
	t.Cleanup(m.Close)
	m.SetStanding(func(h protocol.ConnectedHost) bool { return h.ID == "control" })
	m.Report("control", []protocol.FleetMember{{ServerID: "control", Name: "studio", Online: true}, {ServerID: "beta", Name: "beta", Online: true}})
	m.Sync()

	var h protocol.ConnectedHost
	for deadline := time.Now().Add(20 * time.Second); h.Status != LinkError; time.Sleep(5 * time.Millisecond) {
		if h = m.Overlay([]protocol.ConnectedHost{control})[0]; time.Now().After(deadline) {
			t.Fatalf("the refused control computer is %q", h.Status)
		}
	}
	if h.Error == "" {
		t.Error("nothing says why it was refused")
	}
	for deadline := time.Now().Add(5 * time.Second); m.Reachable("beta"); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("beta still counts as online because the refused computer said so")
		}
	}
}

// The control computer says nothing of how far away a host is from here, which a link that is up knows.
func TestAConnectedHostKeepsWhatItsLinkKnows(t *testing.T) {
	m := &LinkManager{
		links:    map[string]*hostLink{"mac": {status: LinkOnline, serverID: "mac", latency: 12, version: "1.2.3"}},
		reported: map[string]protocol.FleetMember{"mac": {ServerID: "mac", Online: true, Version: "1.2.2"}},
	}
	if h := m.Overlay([]protocol.ConnectedHost{{ID: "mac", ServerID: "mac"}})[0]; h.Status != LinkOnline || h.LatencyMs != 12 || h.Version != "1.2.3" {
		t.Errorf("%+v", h)
	}
}

func TestSSHThatIsNotGreetedRanOutOfTime(t *testing.T) {
	for detail, want := range map[string]bool{
		"Connection timed out during banner exchange":                  true,
		"banner exchange: Connection to 10.0.0.2 port 22: Broken pipe": true,
		"kex_exchange_identification: read: Connection reset by peer":  true,
		"ssh: connect to host box port 22: Connection refused":         false,
		"ssh: Could not resolve hostname box: Name not known":          false,
		"ssh: connect to host box port 22: Connection timed out":       true,
		"ssh: connect to host box port 22: Operation timed out":        true,
	} {
		err := fmt.Errorf("dial: %w", &sshtunnel.BootstrapError{Code: sshtunnel.ErrUnreachable, Detail: detail})
		if ranOutOfTime(err) != want {
			t.Errorf("%s: want %v", detail, want)
		}
	}
	if ranOutOfTime(&sshtunnel.BootstrapError{Code: sshtunnel.ErrDaemonNotRunning, Detail: "timed out"}) {
		t.Error("ErrDaemonNotRunning must not count as ranOutOfTime")
	}
	if !ranOutOfTime(fmt.Errorf("read: %w", os.ErrDeadlineExceeded)) {
		t.Error("os.ErrDeadlineExceeded must count as ranOutOfTime")
	}
	if !ranOutOfTime(timeoutNetErr{timeout: true}) {
		t.Error("net.Error timeout must count as ranOutOfTime")
	}
	if ranOutOfTime(timeoutNetErr{timeout: false}) {
		t.Error("non-timeout net.Error must not count as ranOutOfTime")
	}
}

type timeoutNetErr struct{ timeout bool }

func (e timeoutNetErr) Error() string   { return "net err" }
func (e timeoutNetErr) Timeout() bool   { return e.timeout }
func (e timeoutNetErr) Temporary() bool { return false }

func TestTransientDropReconnectsWithoutFlashingOffline(t *testing.T) {
	var dropFirst atomic.Bool
	dropFirst.Store(true)
	var mu sync.Mutex
	var activeConn *websocket.Conn
	connected := make(chan int, 8)
	var count atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		n := int(count.Add(1))
		mu.Lock()
		activeConn = conn
		mu.Unlock()
		for {
			_, data, err := conn.Read(r.Context())
			if err != nil {
				return
			}
			var env protocol.Envelope
			_ = json.Unmarshal(data, &env)
			switch env.Type {
			case protocol.EnvelopeHello:
				info, _ := json.Marshal(protocol.ServerInfoPayload{
					Status:          "server_info",
					ServerID:        "remote-mac",
					Version:         "1.2.3",
					ProtocolVersion: protocol.ProtocolVersion,
				})
				b, _ := json.Marshal(protocol.Envelope{Type: protocol.EnvelopeStatus, Payload: info})
				_ = conn.Write(r.Context(), websocket.MessageText, b)
				connected <- n
			case protocol.EnvelopePing:
				b, _ := json.Marshal(protocol.Envelope{Type: protocol.EnvelopePong, Timestamp: env.Timestamp})
				_ = conn.Write(r.Context(), websocket.MessageText, b)
			}
		}
	}))
	t.Cleanup(srv.Close)

	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws"
	h, err := st.SaveConnectedHost(protocol.ConnectedHost{ID: "mac", Name: "macbook", URL: wsURL})
	if err != nil {
		t.Fatal(err)
	}

	var statusMu sync.Mutex
	var seenStatuses []string
	var m *LinkManager
	m = NewLinkManager(st, "local", func() {
		if m == nil {
			return
		}
		s := m.hostStatus(h)
		statusMu.Lock()
		seenStatuses = append(seenStatuses, s)
		statusMu.Unlock()
	})
	t.Cleanup(m.Close)
	m.Sync()

	select {
	case <-connected:
	case <-time.After(10 * time.Second):
		t.Fatal("initial connection did not complete")
	}
	for deadline := time.Now().Add(5 * time.Second); m.hostStatus(h) != LinkOnline; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("status = %q, want %q", m.hostStatus(h), LinkOnline)
		}
	}

	// Clear history after initial online, then sever the socket once while the daemon stays up.
	statusMu.Lock()
	seenStatuses = nil
	statusMu.Unlock()
	mu.Lock()
	first := activeConn
	mu.Unlock()
	if dropFirst.Swap(false) && first != nil {
		_ = first.CloseNow()
	}

	select {
	case n := <-connected:
		if n < 2 {
			t.Fatalf("expected reconnect, got connection #%d", n)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("transient drop did not reconnect promptly")
	}
	for deadline := time.Now().Add(5 * time.Second); m.hostStatus(h) != LinkOnline; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("status after reconnect = %q, want %q", m.hostStatus(h), LinkOnline)
		}
	}
	statusMu.Lock()
	got := append([]string(nil), seenStatuses...)
	statusMu.Unlock()
	for _, s := range got {
		if s == LinkOffline {
			t.Fatalf("transient drop flashed %q (history: %v)", LinkOffline, got)
		}
	}
}

// A host that takes every connection and drops it at once is away like one that takes none: it is asked less and less often, and it is back only once a connection lasts.
func TestAHostThatDropsEveryConnectionIsAway(t *testing.T) {
	step, uptime := linkRetryStep, linkQuickRetryMinUptime
	linkRetryStep, linkQuickRetryMinUptime = 40*time.Millisecond, 400*time.Millisecond
	t.Cleanup(func() { linkRetryStep, linkQuickRetryMinUptime = step, uptime })

	var keep atomic.Bool
	var count atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		if _, _, err := conn.Read(r.Context()); err != nil {
			return
		}
		info, _ := json.Marshal(protocol.ServerInfoPayload{Status: "server_info", ServerID: "remote-mac", Version: "1.2.3", ProtocolVersion: protocol.ProtocolVersion})
		b, _ := json.Marshal(protocol.Envelope{Type: protocol.EnvelopeStatus, Payload: info})
		_ = conn.Write(r.Context(), websocket.MessageText, b)
		count.Add(1)
		if keep.Load() {
			_, _, _ = conn.Read(r.Context())
			return
		}
		time.Sleep(20 * time.Millisecond)
	}))
	t.Cleanup(srv.Close)
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	h, err := st.SaveConnectedHost(protocol.ConnectedHost{ID: "mac", Name: "macbook", URL: "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws"})
	if err != nil {
		t.Fatal(err)
	}
	m := NewLinkManager(st, "local", func() {})
	t.Cleanup(m.Close)
	m.Sync()

	until := func(what string, ok func() bool) {
		t.Helper()
		for deadline := time.Now().Add(20 * time.Second); !ok(); time.Sleep(2 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for %s: %s after %d connections", what, m.hostStatus(h), count.Load())
			}
		}
	}
	until("the host to be away", func() bool { return m.hostStatus(h) == LinkOffline })
	if n := count.Load(); n != linkLost {
		t.Errorf("away after %d connections, want %d", n, linkLost)
	}
	since, before := time.Now(), count.Load()
	until("more connections", func() bool {
		if s := m.hostStatus(h); s == LinkOnline || m.Reconnecting(h.ID) {
			t.Fatalf("a host that drops its connections is %s, reconnecting = %v", s, m.Reconnecting(h.ID))
		}
		return count.Load() >= before+3
	})
	// The pauses after the fifth, sixth and seventh connection.
	if took := time.Since(since); took < 17*linkRetryStep {
		t.Errorf("three more connections within %s, so the pauses do not grow", took)
	}

	keep.Store(true)
	until("the host to be back", func() bool { return m.hostStatus(h) == LinkOnline })
}

func TestReportedOnlineIncludesBusyAndReconnecting(t *testing.T) {
	m := &LinkManager{links: map[string]*hostLink{
		"a": {status: LinkOnline, cli: client.New(client.Options{}, client.EventHandlers{}), serverID: "srv-online", version: "1.0.0"},
		"b": {status: LinkBusy, serverID: "srv-busy", version: ""},
		"c": {status: LinkConnecting, reconnecting: true, serverID: "srv-reconnecting", version: "1.0.0"},
		"d": {status: LinkConnecting, reconnecting: false, serverID: "srv-initial"},
		"e": {status: LinkOffline, serverID: "srv-offline", version: "1.0.0"},
		"f": {status: LinkError, serverID: "srv-error", version: "1.0.0"},
	}}
	got := m.reportedOnline()
	for _, id := range []string{"srv-online", "srv-busy", "srv-reconnecting"} {
		if _, ok := got[id]; !ok {
			t.Errorf("%s missing from reportedOnline: %+v", id, got)
		}
	}
	for _, id := range []string{"srv-initial", "srv-offline", "srv-error"} {
		if _, ok := got[id]; ok {
			t.Errorf("%s unexpectedly present in reportedOnline: %+v", id, got)
		}
	}
}

func TestProbeMarksTimedOutReachableHostBusy(t *testing.T) {
	// A listener that accepts TCP connections but never writes an HTTP response simulates a busy daemon.
	silentLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var accepted []net.Conn
	go func() {
		for {
			c, err := silentLn.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			accepted = append(accepted, c)
			mu.Unlock()
		}
	}()
	t.Cleanup(func() {
		_ = silentLn.Close()
		mu.Lock()
		for _, c := range accepted {
			_ = c.Close()
		}
		mu.Unlock()
	})
	closedLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closedAddr := closedLn.Addr().String()
	_ = closedLn.Close()

	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	m := NewManager(st)
	m.httpCli = &http.Client{Timeout: 250 * time.Millisecond}
	if _, err := m.AddHost(protocol.ConnectedHost{ID: "busy", Name: "busy-mac", URL: "ws://" + silentLn.Addr().String() + "/ws"}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.AddHost(protocol.ConnectedHost{ID: "down", Name: "down-mac", URL: "ws://" + closedAddr + "/ws"}); err != nil {
		t.Fatal(err)
	}
	probed, err := m.ProbeHosts(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]protocol.ConnectedHost{}
	for _, h := range probed {
		byID[h.ID] = h
	}
	if h := byID["busy"]; h.Status != LinkBusy || h.Error != busyMessage {
		t.Fatalf("busy host probed as %q (%q), want %q (%q)", h.Status, h.Error, LinkBusy, busyMessage)
	}
	if h := byID["down"]; h.Status != LinkOffline {
		t.Fatalf("down host probed as %q, want %q", h.Status, LinkOffline)
	}
}

func TestDialAddress(t *testing.T) {
	for url, want := range map[string]string{
		"ws://10.0.0.1:6767/ws":  "10.0.0.1:6767",
		"wss://kaji.example/ws":  "kaji.example:443",
		"ws://[fd00::1]:6767/ws": "[fd00::1]:6767",
		"nonsense":               "",
	} {
		if got := dialAddress(t.Context(), url); got != want {
			t.Errorf("%s: %q, want %q", url, got, want)
		}
	}
}

// The list of hosts shows why one is away to people who do not know the libraries the link is made of.
func TestAnAwayHostSaysWhyInPlainWords(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	_, refused := net.Dial("tcp", addr)
	if refused == nil {
		t.Fatal("something listens at the closed port")
	}
	dial := func(cause error) error {
		return fmt.Errorf("failed to WebSocket dial: %w", &net.OpError{Op: "dial", Net: "tcp", Addr: &net.TCPAddr{IP: net.IPv4(192, 0, 2, 1), Port: 6767}, Err: cause})
	}
	for want, err := range map[string]error{
		"it ended the connection: the daemon shuts down":          fmt.Errorf("connection lost: failed to get reader: %w", websocket.CloseError{Code: websocket.StatusGoingAway, Reason: "the daemon shuts down"}),
		"no daemon listens at " + addr + " (connection refused)":  fmt.Errorf("failed to WebSocket dial: %w", refused),
		"nothing answers at 192.0.2.1:6767":                       dial(timeoutNetErr{timeout: true}),
		"the name studio.example is unknown":                      dial(&net.DNSError{Err: "no such host", Name: "studio.example", IsNotFound: true}),
		"pairing invitation is invalid, expired, or already used": errors.New("pairing invitation is invalid, expired, or already used"),
	} {
		if got := offlineReason(err); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
}
