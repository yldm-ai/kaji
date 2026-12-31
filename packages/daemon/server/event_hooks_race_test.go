//go:build !js

package server

import (
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/automation/eventhooks"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestEventHooksConcurrentRecordWatchUnwatch is a -race regression test verifying that
// unwatch synchronizes h.watchers under logMu alongside watch and record.
func TestEventHooksConcurrentRecordWatchUnwatch(t *testing.T) {
	cfgMgr, err := config.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	d := &Daemon{cfgMgr: cfgMgr}
	ctrlSender := eventhooks.New("srv-race", "", func() protocol.EventWebhookConfig { return protocol.EventWebhookConfig{} }, nil, nil)
	hookSender := eventhooks.New("srv-race", "", func() protocol.EventWebhookConfig { return protocol.EventWebhookConfig{} }, nil, nil)
	t.Cleanup(func() {
		ctrlSender.Close(time.Second)
		hookSender.Close(time.Second)
	})
	d.control = &controlCenter{
		d:              d,
		local:          &controlHost{serverID: "srv-race", name: "local", online: true, sessions: map[string]protocol.ControlSession{}},
		hosts:          map[string]*controlHost{},
		hostByServerID: map[string]*controlHost{},
		tasks:          map[string]store.ControlTask{},
		taskBySession:  map[[2]string]string{},
		sender:         ctrlSender,
	}
	h := &eventHooks{
		d:        d,
		sender:   hookSender,
		sessions: map[string]protocol.ControlSession{},
		idle:     map[string]*time.Timer{},
		epoch:    "ep-race",
		watchers: map[*wsClient]struct{}{},
	}

	const workers = 8
	const iters = 250

	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range iters {
				c := &wsClient{
					sendCh: make(chan outboundFrame, workers*iters+16),
				}
				h.watch(c, protocol.ControlWatchRequest{})
				h.record(protocol.HookEvent{
					Type: protocol.HookHostGC,
				}, false)
				h.unwatch(c)
			}
		}()
	}
	wg.Wait()

	h.logMu.Lock()
	left := len(h.watchers)
	h.logMu.Unlock()
	if left != 0 {
		t.Fatalf("expected 0 remaining watchers, got %d", left)
	}
}
