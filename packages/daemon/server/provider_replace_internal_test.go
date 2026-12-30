//go:build !js

package server

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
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

// A settings change retires the previous provider registry without cutting off an in-flight quota question, so closing the daemon must close retired registries too.
func TestCloseEndsQuotaQuestionsOnRetiredProviders(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script helper")
	}
	dir := t.TempDir()
	home := filepath.Join(dir, "home")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	asked := filepath.Join(dir, "asked")
	bin := filepath.Join(dir, "codex")
	script := fmt.Sprintf("#!/bin/sh\nif [ \"$1\" = \"--version\" ]; then echo \"codex-cli 0.99.0\"; exit 0; fi\ntouch %q\nexec sleep 60\n", asked)
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := fmt.Sprintf("providers:\n  codex:\n    binary_path: %q\n", bin)
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}

	d, err := Start(Options{HomeDir: home, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	closed := false
	defer func() {
		if !closed {
			d.Close()
		}
	}()

	done := make(chan error, 1)
	go func() {
		_, err := d.providers().CodexUsage(context.Background(), "codex")
		done <- err
	}()
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(asked); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("Codex quota helper was not started")
		}
	}

	// Replacing providers retires the old registry while leaving the quota question alive.
	d.replaceProviders()
	select {
	case err := <-done:
		t.Fatalf("quota question ended when the registry was retired: %v", err)
	case <-time.After(100 * time.Millisecond):
	}

	closed = true
	d.Close()
	select {
	case err := <-done:
		if err == nil {
			t.Error("expected canceled quota question to return an error")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("quota question on retired registry outlived Daemon.Close")
	}
}
