//go:build !js && !ios && !android

package service

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestAnOlderDefinitionGetsTheProcessType(t *testing.T) {
	now := RenderPlist(testSpec)
	old := strings.Replace(now, plistProcessType, "", 1)
	if old == now {
		t.Fatal("the definition names no process type")
	}
	if got := withProcessType(old); got != now {
		t.Errorf("an older definition became\n%s", got)
	}
	for _, same := range []string{now, strings.Replace(now, "Interactive", "Background", 1), "", "<plist><dict></dict></plist>"} {
		if got := withProcessType(same); got != same {
			t.Errorf("%q was changed to %q", same, got)
		}
	}
}

func TestRaisePriorityLeavesTheServiceOfAnotherHome(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("launchd only")
	}
	user := t.TempDir()
	t.Setenv("HOME", user)
	if err := RaisePriority(testSpec.Home); err != nil {
		t.Fatalf("without a service: %v", err)
	}
	path := FilePath("darwin", user)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	now := RenderPlist(testSpec)
	old := strings.Replace(now, plistProcessType, "", 1)
	if err := os.WriteFile(path, []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ home, want string }{{t.TempDir(), old}, {testSpec.Home, now}, {testSpec.Home, now}} {
		if err := RaisePriority(c.home); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if string(b) != c.want {
			t.Fatalf("after the daemon of %s started, the definition is\n%s", c.home, b)
		}
	}
}
