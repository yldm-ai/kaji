//go:build unix && !ios && !android

package terminal

import (
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestAWorkerThatCannotBeReachedKeepsItsFiles restores terminals while the socket of a living worker cannot be opened, and again when it can. Those of a worker that ended go.
func TestAWorkerThatCannotBeReachedKeepsItsFiles(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root opens every socket")
	}
	// The address of a socket has to be short.
	state, err := os.MkdirTemp("/tmp", "kaji-pty")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(state) })
	dir := filepath.Join(state, "terminals")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	socket, meta := filepath.Join(dir, "t1.sock"), filepath.Join(dir, "t1.json")
	worker, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer worker.Close()
	worker.SetUnlinkOnClose(false)
	b, err := json.Marshal(workerMeta{Info: protocol.TerminalInfo{ID: "t1", Rows: 24, Cols: 80}, SocketPath: socket})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(meta, b, 0o600); err != nil {
		t.Fatal(err)
	}
	restore := func() int {
		m := NewManager(nil)
		m.SetWorkerLauncher("", nil, state)
		defer m.DetachAll()
		return m.RestoreDetached()
	}
	if err := os.Chmod(socket, 0); err != nil {
		t.Fatal(err)
	}
	if n := restore(); n != 0 {
		t.Fatalf("restored %d terminals through a closed socket", n)
	}
	if err := os.Chmod(socket, 0o600); err != nil {
		t.Fatalf("the socket of the worker is gone: %v", err)
	}
	if n := restore(); n != 1 {
		t.Fatalf("restored %d terminals of a living worker, want 1", n)
	}
	if err := worker.Close(); err != nil {
		t.Fatal(err)
	}
	if n := restore(); n != 0 {
		t.Fatalf("restored %d terminals of a worker that ended", n)
	}
	for _, path := range []string{meta, socket} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Errorf("%s of a worker that ended is still there: %v", filepath.Base(path), err)
		}
	}
}
