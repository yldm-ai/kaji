//go:build !js

package server

import (
	"net"
	"sync"
	"testing"
	"time"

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
