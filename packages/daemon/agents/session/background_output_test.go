//go:build !js

package session

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestBackgroundWorkOutput(t *testing.T) {
	mgr, _ := newTestManager(t)
	ag, err := mgr.Create(protocol.CreateSessionRequest{WorkspaceID: "ws", Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "b1.output")
	r := &sessionReporter{m: mgr, sessionID: ag.ID, provider: "claude"}
	r.OnBackgroundWork([]providers.BackgroundWorkInput{{ID: "b1", Command: "make", OutputFile: file}, {ID: "b2", Command: "sleep 9"}})
	snap, _ := mgr.Get(ag.ID)
	if len(snap.BackgroundWork) != 2 || !snap.BackgroundWork[0].HasOutput || snap.BackgroundWork[1].HasOutput {
		t.Fatalf("background work = %+v", snap.BackgroundWork)
	}
	read := func(id string) (protocol.BackgroundWorkOutputResponse, error) {
		return mgr.BackgroundWorkOutput(protocol.BackgroundWorkOutputRequest{SessionID: ag.ID, ItemID: id})
	}
	if out, err := read("b1"); err != nil || out.Output != "" {
		t.Fatalf("before the first line: %+v, %v", out, err)
	}
	if err := os.WriteFile(file, []byte("\x1b[32mok\x1b[0m\r\n10%\r60%\r100%\ndone\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := read("b1"); err != nil || out.Output != "ok\n100%\ndone\n" || out.Cut {
		t.Fatalf("output = %+v, %v", out, err)
	}
	if err := os.WriteFile(file, []byte(strings.Repeat("a line of output\n", 5000)), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := read("b1"); err != nil || !out.Cut || len(out.Output) > backgroundOutputBytes || !strings.HasPrefix(out.Output, "a line of output\n") {
		t.Fatalf("the end of a long output: %d bytes, cut %v, %v", len(out.Output), out.Cut, err)
	}
	if _, err := read("b2"); err == nil {
		t.Error("work without output was read")
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(t.TempDir(), "elsewhere"), file); err == nil {
		if _, err := read("b1"); err == nil {
			t.Error("a link was followed")
		}
	}
	r.OnBackgroundWork(nil)
	if _, err := read("b1"); err == nil {
		t.Error("the output of work that ended was read")
	}
}
