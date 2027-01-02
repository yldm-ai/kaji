//go:build !js

package gitbin

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestGitIsFoundOnceItIsInstalled(t *testing.T) {
	looks, ok := 0, false
	was := works
	works = func(string) bool { looks++; return ok }
	forget := func() { working.Store(""); broken.Store(0) }
	forget()
	t.Cleanup(func() { works = was; forget() })
	bin := t.TempDir()
	t.Setenv("PATH", bin)

	if err := Command(context.Background(), "--version").Run(); !errors.Is(err, ErrMissing) || looks != 0 {
		t.Fatalf("a command without git ends with %v after %d looks", err, looks)
	}
	name := "git"
	if runtime.GOOS == "windows" {
		name = "git.exe"
	}
	if err := os.WriteFile(filepath.Join(bin, name), nil, 0o755); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if !Missing() {
			t.Fatal("a git that does not work counts as installed")
		}
	}
	if looks != 1 {
		t.Fatalf("looked at git %d times in a moment", looks)
	}
	ok = true
	broken.Store(time.Now().Add(-lookAgain).UnixNano())
	if Missing() || Missing() || looks != 2 {
		t.Fatalf("git is not found after it was installed, after %d looks", looks)
	}
	if err := os.Remove(filepath.Join(bin, name)); err != nil {
		t.Fatal(err)
	}
	if !Missing() {
		t.Fatal("git is not missed after it was removed")
	}
}

func TestGitDoesNotGetThePasswordOfTheDaemon(t *testing.T) {
	t.Setenv("KAJI_PASSWORD", "opens-the-daemon")
	out, err := Command(t.Context(), "-c", `alias.seen=!printf '%s' "${KAJI_PASSWORD-none}"`, "seen").Output()
	if err != nil || string(out) != "none" {
		t.Fatalf("a command of the repository sees %q, %v", out, err)
	}
}
