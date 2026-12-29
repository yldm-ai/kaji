package state

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A file that the daemon refuses must be refused when it is picked, not after it was sent.
func TestUploadLimitIsTheDaemons(t *testing.T) {
	var s *AppState
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1/ws", SkipFirstRun: true})
		return ui.Toasts{Toaster: s.Toasts}
	})
	file := filepath.Join(t.TempDir(), "recording.mov")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for size, want := range map[int64]bool{protocol.MaxFileDownloadBytes: true, protocol.MaxFileDownloadBytes + 1: false} {
		if err := os.Truncate(file, size); err != nil {
			t.Fatal(err)
		}
		if got := s.checkUploadSize(file); got != want {
			t.Errorf("a file of %d bytes may be attached = %v, want %v", size, got, want)
		}
	}
}
