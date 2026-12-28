//go:build !js

package server

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestAnyEntryReachesTheWholeCluster is the acceptance test of a promise: whichever computer a device enters by, it opens a session on every other one, cloud nodes included. A list that says "online" is not enough. The second round has the entry in the middle of an exchange of the fleet whose ssh does not come back, as on a laptop that is busy with builds.
func TestAnyEntryReachesTheWholeCluster(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 110*time.Second)
	defer cancel()
	control, a, b := newControlledHosts(t, ctx)
	node := startMockDaemon(t, t.TempDir(), "127.0.0.1:0")
	if _, err := control.store.SaveConnectedHost(protocol.ConnectedHost{ID: "cloud-1", Name: "Cloud", URL: node.WSURL()}); err != nil {
		t.Fatal(err)
	}
	control.conn.links.Sync()
	entries := map[string]*placedHost{"control": control, "a": a, "b": b}
	cluster := map[string]string{"control": control.ServerID(), "a": a.ServerID(), "b": b.ServerID(), "cloud": node.ServerID()}
	devices := map[string]*client.Client{}
	for name, entry := range entries {
		devices[name] = entry.phone(t, ctx, protocol.PresetOperator)
		waitFor(t, 20*time.Second, name+" to list the cluster", func() bool {
			control.conn.fleet.Exchange()
			hosts, err := devices[name].ListHubHosts(ctx)
			online := 0
			for _, h := range hosts {
				if h.Status == "online" {
					online++
				}
			}
			return err == nil && online == len(cluster)-1
		})
	}

	// reach opens a whole session from every entry to every other computer, as the owner and as a paired device, and sends a single request as well.
	reach := func(when string) {
		var wg sync.WaitGroup
		for from, entry := range entries {
			for to, id := range cluster {
				if from == to {
					continue
				}
				for who, via := range map[string]*client.Client{"device": devices[from], "owner": entry.cl} {
					wg.Go(func() {
						ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
						defer cancel()
						cl := client.New(client.Options{URL: "ws://unused", ClientType: protocol.ClientDesktop, Dialer: client.RouteDialer(via, id)}, client.EventHandlers{})
						defer cl.Close()
						if err := cl.Connect(ctx); err != nil {
							t.Errorf("%s: the %s opens no session on %s by %s: %v", when, who, to, from, err)
						} else if got := cl.ServerInfo().ServerID; got != id {
							t.Errorf("%s: by %s to %s leads to %s", when, from, to, got)
						}
						if err := via.RouteCall(ctx, id, protocol.MsgProjectListReq, nil, nil); err != nil {
							t.Errorf("%s: the %s asks %s nothing by %s: %v", when, who, to, from, err)
						}
					})
				}
			}
		}
		wg.Wait()
	}
	reach("idle")

	back := make(chan struct{})
	var exchanges sync.WaitGroup
	defer exchanges.Wait()
	defer close(back)
	for _, entry := range entries {
		entry.slowSSH.Store(&back)
		exchanges.Go(entry.conn.fleet.Exchange)
	}
	// The exchanges are at their lookups by then.
	time.Sleep(500 * time.Millisecond)
	reach("while ssh hangs")
}
