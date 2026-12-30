//go:build darwin && !ios

package remotedesktop

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func fakeCLI(t *testing.T, script string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "kaji")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestAGrantThatOnlyANewProcessSeesCounts(t *testing.T) {
	granted := fakeCLI(t, `[ "$1" = `+ScreenGrantUse+` ] && echo `+protocol.RemoteDesktopPermGranted)
	if screen, _ := NewBackend(granted).Permissions(); screen != protocol.RemoteDesktopPermGranted {
		t.Fatalf("screen = %q although a new process may record it", screen)
	}
	want := ScreenPermission()
	for name, script := range map[string]string{"refused": "echo " + protocol.RemoteDesktopPermDenied, "older CLI": "echo unknown command >&2; exit 1"} {
		if screen, _ := NewBackend(fakeCLI(t, script)).Permissions(); screen != want {
			t.Errorf("%s: screen = %q, want this process's own %q", name, screen, want)
		}
	}
}
