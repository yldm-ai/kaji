//go:build !js && !ios && !android

package localdaemon

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// An AppImage is a mount that goes when the app quits, so its commands run from a copy.
func TestCommandsOfAnAppImageOutliveIt(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("AppImages are for Linux")
	}
	mount, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(t.TempDir(), "commands")
	sleep, err := exec.LookPath("sleep")
	if err != nil {
		t.Skip(err)
	}
	program, err := os.ReadFile(sleep)
	if err != nil {
		t.Fatal(err)
	}
	put := func(at time.Time) {
		t.Helper()
		for _, name := range bundledCommands {
			path := filepath.Join(mount, name)
			if err := os.WriteFile(path, program, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(path, at, at); err != nil {
				t.Fatal(err)
			}
		}
	}
	keep := func(version string) string {
		t.Helper()
		dir, err := keepCommands(root, mount, version)
		if err != nil {
			t.Fatal(err)
		}
		if dir != filepath.Join(root, "current") {
			t.Fatalf("the commands are in %s", dir)
		}
		real, err := filepath.EvalSymlinks(filepath.Join(dir, "kaji-cli"))
		if err != nil {
			t.Fatal(err)
		}
		return filepath.Dir(real)
	}
	versions := func() int {
		t.Helper()
		found, err := filepath.Glob(filepath.Join(root, "*-*"))
		if err != nil {
			t.Fatal(err)
		}
		return len(found)
	}

	put(time.Unix(1_800_000_000, 0))
	first := keep("0.2.1.1")
	if again := keep("0.2.1.1"); again != first || versions() != 1 {
		t.Fatalf("the second start uses %s and not %s, %d versions", again, first, versions())
	}
	for _, name := range bundledCommands {
		if !isExecutable(filepath.Join(first, name)) {
			t.Errorf("%s is not there", name)
		}
	}

	put(time.Unix(1_800_000_100, 0))
	if runtime.GOOS == "linux" {
		// The daemon of the version before still runs.
		daemon := exec.Command(filepath.Join(first, "kaji-cli"), "60")
		daemon.Args[0] = "sleep"
		if err := daemon.Start(); err != nil {
			t.Fatal(err)
		}
		second := keep("0.2.1.2")
		if second == first || versions() != 2 {
			t.Errorf("%s replaced %s while a daemon ran from it, %d versions", second, first, versions())
		}
		_ = daemon.Process.Kill()
		_ = daemon.Wait()
	}
	if keep("0.2.1.2") == first || versions() != 1 {
		t.Errorf("the version nobody runs stayed, %d versions", versions())
	}
	if _, err := os.Stat(filepath.Join(root, "current", "kaji-stage")); err != nil {
		t.Error(err)
	}

	// Kaji itself brings no renderer of films.
	put(time.Unix(1_800_000_200, 0))
	if err := os.Remove(filepath.Join(mount, "kaji-stage")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(keep("0.2.1.3"), "kaji-stage")); !os.IsNotExist(err) {
		t.Errorf("a renderer nobody brought: %v", err)
	}
}

func TestInAppImage(t *testing.T) {
	mount, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		image, appDir, dir string
		want               bool
	}{
		{"/home/dev/Kaji.AppImage", mount, mount, true},
		{"/home/dev/Kaji.AppImage", mount, filepath.Join(mount, "usr", "bin"), true},
		{"/home/dev/Other.AppImage", mount, "/opt/kaji", false}, // started from a terminal inside another AppImage
		{"/home/dev/Kaji.AppImage", mount, mount + "-else", false},
		{"", mount, mount, false},
		{"/home/dev/Kaji.AppImage", "", mount, false},
	} {
		t.Setenv("APPIMAGE", c.image)
		t.Setenv("APPDIR", c.appDir)
		if got := inAppImage(c.dir); got != c.want {
			t.Errorf("%+v: %v", c, got)
		}
	}
}
