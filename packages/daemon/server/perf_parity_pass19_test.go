//go:build !js

package server

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/daemon/agents/session"
	"github.com/yldm-ai/kaji/packages/daemon/internal/realpath"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestPass19SessionCountsParity(t *testing.T) {
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	reg := providers.NewRegistry(protocol.DaemonConfig{})
	t.Cleanup(func() { reg.Close() })

	statuses := []protocol.SessionStatus{
		protocol.SessionStatusRunning,
		protocol.SessionStatusInitializing,
		protocol.SessionStatusIdle,
		protocol.SessionStatusError,
	}
	for i, status := range statuses {
		if _, err := st.SaveSession(protocol.SessionSnapshot{
			ID:          "se-cnt-" + string(rune('a'+i)),
			WorkspaceID: "ws-1",
			Provider:    "demo",
			Status:      status,
			UpdatedAt:   time.Now().UTC(),
		}); err != nil {
			t.Fatal(err)
		}
	}
	am, err := session.NewManager(st, reg)
	if err != nil {
		t.Fatal(err)
	}
	d := &Daemon{sessions: am}

	gotActive, gotRunning := d.sessionCounts()
	wantActive := d.activeSessionCount()
	wantRunning := d.runningSessionCount()
	if gotActive != wantActive || gotRunning != wantRunning {
		t.Fatalf("sessionCounts()=(%d,%d), want (%d,%d)", gotActive, gotRunning, wantActive, wantRunning)
	}
}

func TestPass19MergeWorkspaceEnvInPlaceParity(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("A=1\nB=2\nC=3\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ws := protocol.Workspace{
		ID:  "ws-env",
		Cwd: dir,
		Env: map[string]string{"B": "override", "D": "4"},
	}
	gotMerged, gotUnused, gotPath, gotErr := mergeWorkspaceEnvInPlace(&ws, ws.Cwd, realpath.Plain)
	wantMerged, wantDotEnv, wantPath, wantErr := mergeWorkspaceEnvWith(&ws, ws.Cwd, realpath.Plain)
	wantUnused := unusedOf(wantDotEnv, ws.Env)
	if gotErr != nil || wantErr != nil || gotPath != wantPath {
		t.Fatalf("path/err mismatch: got (%q,%v) want (%q,%v)", gotPath, gotErr, wantPath, wantErr)
	}
	if !reflect.DeepEqual(gotMerged, wantMerged) {
		t.Fatalf("merged mismatch: got %v want %v", gotMerged, wantMerged)
	}
	if !reflect.DeepEqual(gotUnused, wantUnused) {
		t.Fatalf("unused mismatch: got %v want %v", gotUnused, wantUnused)
	}

	// Missing .env case.
	emptyDir := t.TempDir()
	wsEmpty := protocol.Workspace{ID: "ws-empty", Cwd: emptyDir, Env: map[string]string{"K": "V"}}
	m2, u2, _, e2 := mergeWorkspaceEnvInPlace(&wsEmpty, wsEmpty.Cwd, realpath.Plain)
	if e2 != nil || len(u2) != 0 || m2["K"] != "V" || len(m2) != 1 {
		t.Fatalf("missing .env: merged=%v unused=%v err=%v", m2, u2, e2)
	}
}

func TestPass19LazyClientDetachAndWirePool(t *testing.T) {
	c := &wsClient{
		id:        "sock-test",
		transport: benchNoopTransport{},
		sendCh:    make(chan outboundFrame, 4),
	}
	// Closing a client with nil termDetach/fileUploads must succeed cleanly.
	called := false
	if !c.onClose("k1", func() { called = true }) {
		t.Fatal("onClose returned false on open client")
	}
	c.close()
	if !called {
		t.Fatal("expected onClose callback to fire on close")
	}

	// Pool round-trip must reset state cleanly between frames.
	w := getInboundEnvelopeWire()
	if err := w.decode([]byte(`{"type":"session","payload":{"type":"client_heartbeat","requestId":"r1","data":{"appVisible":true}}}`), true, false); err != nil {
		t.Fatal(err)
	}
	if !w.session.hasHB || !w.session.hb.AppVisible {
		t.Fatalf("unexpected hb decode: %+v", w.session)
	}
	putInboundEnvelopeWire(w)

	w2 := getInboundEnvelopeWire()
	if err := w2.decode([]byte(`{"type":"ping","timestamp":123}`), true, true); err != nil {
		t.Fatal(err)
	}
	if w2.Type != protocol.EnvelopePing || w2.Timestamp != 123 || w2.hasSession || w2.session.hasHB {
		t.Fatalf("stale pooled wire state: %+v", w2)
	}
	putInboundEnvelopeWire(w2)
}
