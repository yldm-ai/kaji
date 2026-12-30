//go:build unix && !ios && !android

package terminal

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestShortProgramRunsOnceAndShowsItsOutput starts programs that end before or while the daemon connects to their worker.
func TestShortProgramRunsOnceAndShowsItsOutput(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("KAJI_PTY_WORKER_TEST_HELPER", "1")
	for _, tc := range []struct{ name, wait string }{{"at once", ""}, {"soon", "sleep 0.03\n"}} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			runs := filepath.Join(dir, "runs")
			prog := filepath.Join(dir, "prog")
			if err := os.WriteFile(prog, []byte("#!/bin/sh\necho run >> '"+runs+"'\n"+tc.wait+"echo OUTPUT\nexit 3\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			ended := make(chan protocol.TerminalInfo, 4)
			mgr := NewManager(func(info protocol.TerminalInfo) {
				if !info.Active {
					ended <- info
				}
			})
			state, err := os.MkdirTemp("/tmp", "kaji-pty")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.RemoveAll(state) })
			mgr.SetWorkerLauncher(exe, []string{"-test.run=TestPTYWorkerHelperProcess", "--"}, state)
			info, err := mgr.Create(protocol.CreateTerminalRequest{Cwd: dir, Rows: 24, Cols: 80}, &protocol.TerminalProfile{Shell: prog})
			if err != nil {
				t.Fatal(err)
			}
			select {
			case got := <-ended:
				if got.ExitCode == nil || *got.ExitCode != 3 {
					t.Errorf("exit code = %v, want 3", got.ExitCode)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("the terminal did not end")
			}
			if b, err := os.ReadFile(runs); err != nil || strings.Count(string(b), "run") != 1 {
				t.Errorf("runs = %q, %v; want one", b, err)
			}
			res, err := mgr.CaptureLines(protocol.TerminalCaptureRequest{TerminalID: info.ID})
			if err != nil || !strings.Contains(res.Output, "OUTPUT") {
				t.Errorf("output = %q, %v", res.Output, err)
			}
		})
	}
}
