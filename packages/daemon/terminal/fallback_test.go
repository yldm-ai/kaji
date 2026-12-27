//go:build unix && !ios && !android

package terminal

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestTerminalWithoutItsOwnProcessSaysSo opens a terminal whose worker ends at once, so the terminal runs inside the daemon and ends with it.
func TestTerminalWithoutItsOwnProcessSaysSo(t *testing.T) {
	var log bytes.Buffer
	m := NewManager(nil)
	t.Cleanup(m.CloseAll)
	m.SetLogger(slog.New(slog.NewTextHandler(&log, nil)))
	m.SetWorkerLauncher("/bin/sh", []string{"-c", "exit 3"}, t.TempDir())
	info, err := m.Create(protocol.CreateTerminalRequest{Cwd: t.TempDir()}, &protocol.TerminalProfile{Shell: "/bin/cat"})
	if err != nil {
		t.Fatal(err)
	}
	if out, err := m.Capture(info.ID); err != nil || !strings.Contains(out, "ends when Kaji restarts") {
		t.Errorf("the terminal shows %q, %v", out, err)
	}
	if got := log.String(); !strings.Contains(got, info.ID) || !strings.Contains(got, "exit status 3") {
		t.Errorf("the log says %q", got)
	}
}
