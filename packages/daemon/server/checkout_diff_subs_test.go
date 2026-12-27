//go:build !js && !windows

package server

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestDiffTellsOfAChangeWhileItIsRead edits a file after git has read it for a diff and before the diff is there. The next diff has to follow at once instead of with the fallback refresh.
func TestDiffTellsOfAChangeWhileItIsRead(t *testing.T) {
	real, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git is not installed")
	}
	bin := t.TempDir()
	hold, held := filepath.Join(bin, "hold"), filepath.Join(bin, "held")
	script := "#!/bin/sh\ncase \" $* \" in *' --ours '*)\n  if [ -e '" + hold + "' ]; then\n    '" + real + "' \"$@\" > '" + bin + "/out.'$$\n    : > '" + held + "'\n    while [ -e '" + hold + "' ]; do sleep 0.02; done\n    exec cat '" + bin + "/out.'$$\n  fi;;\nesac\nexec '" + real + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	repo := seedCheckoutRepo(t)
	d, cl, ctx := startCheckoutDaemon(t)
	// Only the refreshes of this test count.
	d.watcher.SetOnTouch(func(string) {})

	// during runs op and edits the file while git has read it and op waits for the answer.
	during := func(op func(), edited string) {
		t.Helper()
		if err := os.WriteFile(hold, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Remove(hold) })
		done := make(chan struct{})
		go func() { defer close(done); op() }()
		waitFor(t, 15*time.Second, "git to read the file", func() bool {
			_, err := os.Stat(held)
			return err == nil
		})
		writeFile(t, repo, "app.txt", edited)
		d.refreshCheckoutDiffs(absRoot(repo))
		if err := os.Remove(hold); err != nil {
			t.Fatal(err)
		}
		<-done
		_ = os.Remove(held)
	}
	updates := make(chan protocol.CheckoutDiffResponse, 8)
	wantAdded := func(n int) {
		t.Helper()
		for deadline := time.After(5 * time.Second); ; {
			select {
			case r := <-updates:
				if len(r.Files) == 1 && r.Files[0].Additions == n {
					return
				}
			case <-deadline:
				t.Fatalf("no diff with %d added lines", n)
			}
		}
	}

	during(func() {
		if _, err := cl.SubscribeCheckoutDiff(ctx, protocol.CheckoutDiffSubscribeRequest{Cwd: repo}, func(r protocol.CheckoutDiffResponse) { updates <- r }); err != nil {
			t.Error(err)
		}
	}, "one\ntwo\n")
	wantAdded(1)
	writeFile(t, repo, "app.txt", "one\ntwo\nthree\n")
	during(func() { d.refreshCheckoutDiffs(absRoot(repo)) }, "one\ntwo\nthree\nfour\n")
	wantAdded(3)
}
