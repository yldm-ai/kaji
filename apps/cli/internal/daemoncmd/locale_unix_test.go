//go:build unix && !ios && !android

package daemoncmd

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/workspace/terminal"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// launchd and the Finder start a daemon without a locale. The shell of its terminals then took each byte of a character for a key of its own.
func TestChineseInputInATerminalOfAService(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PATH", os.Getenv("PATH"))
	for _, name := range []string{"LC_ALL", "LC_CTYPE", "LANG"} {
		t.Setenv(name, "")
		os.Unsetenv(name)
	}
	prepareDaemonEnv()

	m := terminal.NewManager(nil)
	defer m.CloseAll()
	info, err := m.Create(protocol.CreateTerminalRequest{WorkspaceID: "ws", Cwd: t.TempDir(), Rows: 24, Cols: 80}, &protocol.TerminalProfile{Shell: "/bin/sh"})
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range []byte("printf 'result:%s:\\n' '汉字'\r") {
		if err := m.WriteInputBySlot(info.Slot, "desktop", []byte{b}); err != nil {
			t.Fatal(err)
		}
	}
	var screen string
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(30 * time.Millisecond) {
		if screen, err = m.Capture(info.ID); err == nil && strings.Contains(screen, "result:汉字:") {
			return
		}
	}
	t.Fatalf("the shell shows (%v):\n%s", err, screen)
}
