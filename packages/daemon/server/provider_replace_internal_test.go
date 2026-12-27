//go:build !js

package server

import (
	"slices"
	"sync"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Settings changed one right after the other are served at the same time. The providers the daemon then runs with must have all of them.
func TestProvidersFollowParallelConfigChanges(t *testing.T) {
	d := startTestDaemon(t, t.TempDir())
	var ids []string
	for _, e := range providers.ACPCatalog() {
		if e.Plugin == "" && !providers.IsBuiltinProvider(e.ID) {
			ids = append(ids, e.ID)
		}
	}
	if len(ids) < 4 {
		t.Fatalf("too few ACP presets: %v", ids)
	}
	for _, group := range slices.Collect(slices.Chunk(ids, 4)) {
		var wg sync.WaitGroup
		for _, id := range group {
			wg.Go(func() {
				d.handleSessionRPC(t.Context(), newIdleClient(id), sessionRequest(t, protocol.MsgACPCatalogAddReq, protocol.ACPCatalogAddRequest{ID: id}))
			})
		}
		wg.Wait()
		for _, id := range group {
			if _, ok := d.providers().Get(id); !ok {
				t.Fatalf("%s is in the config, but the daemon runs without it", id)
			}
		}
	}
}

// The daemon looks at its providers by itself, also while a change of the config replaces them. Whoever looks finds all of them.
func TestProvidersStayCompleteWhileTheyAreReplaced(t *testing.T) {
	d := startMockDaemon(t, t.TempDir(), "127.0.0.1:0")
	mock := d.opts.Providers[0]
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Go(func() {
		for {
			select {
			case <-stop:
				return
			default:
			}
			if p, ok := d.providers().Get(mock.ID()); !ok || p != mock {
				t.Errorf("found %T instead of the provider of the options", p)
				return
			}
		}
	})
	for range 20 {
		d.replaceProviders()
	}
	close(stop)
	wg.Wait()
}
