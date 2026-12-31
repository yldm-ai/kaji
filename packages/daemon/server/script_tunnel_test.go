//go:build !js && !windows

package server

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/fleet/tunnels"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestNoTunnelStaysForAScriptThatEnded has a script end after it was found running and before its tunnel is there, when its end finds no tunnel to close.
func TestNoTunnelStaysForAScriptThatEnded(t *testing.T) {
	d := startTestDaemon(t, t.TempDir())
	cl := dialTestClient(t, t.Context(), client.Options{URL: d.WSURL()}, client.EventHandlers{})
	cwd := t.TempDir()
	if err := os.WriteFile(filepath.Join(cwd, "kaji.yaml"), []byte("scripts:\n  - id: web\n    type: service\n    command: sleep 60\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	created, err := cl.CreateWorkspace(t.Context(), protocol.CreateWorkspaceRequest{Cwd: cwd, Title: "Scripts"})
	if err != nil {
		t.Fatal(err)
	}
	ws := created.Workspace
	bin := filepath.Join(t.TempDir(), "fake-tunnel")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\necho https://web.example.test\nexec sleep 60\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	stop := true
	if err := d.tunnels.RegisterProvider(tunnels.Provider{ID: "fake", Label: "Fake", Binary: bin, URLPattern: regexp.MustCompile(`https://\S+`), Args: func(string, protocol.TunnelExposureTarget) []string {
		if stop {
			if err := d.scripts.Stop(ws.ID, cwd, "web"); err != nil {
				t.Error(err)
			}
			// Stop only asks the script to end. Until it has, a tunnel to it is allowed.
			for deadline := time.Now().Add(5 * time.Second); len(d.scripts.Running()) != 0; time.Sleep(5 * time.Millisecond) {
				if time.Now().After(deadline) {
					t.Error("the script does not end")
					break
				}
			}
		}
		return nil
	}}); err != nil {
		t.Fatal(err)
	}
	d.tunnels.SetBinaryPath("fake", bin)
	start := func() {
		t.Helper()
		if st, err := cl.StartScript(t.Context(), ws.ID, cwd, "web"); err != nil || st.Port == 0 {
			t.Fatalf("start: %+v, %v", st, err)
		}
	}
	start()
	t.Cleanup(func() { _ = d.scripts.Stop(ws.ID, cwd, "web") })
	req := protocol.ScriptTunnelRequest{WorkspaceID: ws.ID, ScriptID: "web", ProviderID: "fake"}
	if e, err := cl.OpenScriptTunnel(t.Context(), req); err == nil || !strings.Contains(err.Error(), "ended") {
		t.Errorf("a tunnel to nothing: %+v, %v", e, err)
	}
	if left := d.tunnels.List(); len(left) != 0 {
		t.Errorf("tunnels that stay: %+v", left)
	}
	stop = false
	start()
	if e, err := cl.OpenScriptTunnel(t.Context(), req); err != nil || e.URL != "https://web.example.test" {
		t.Errorf("the tunnel of a running script: %+v, %v", e, err)
	}
	if err := d.scripts.Stop(ws.ID, cwd, "web"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the tunnel closes with its script", func() bool { return len(d.tunnels.List()) == 0 })
}
