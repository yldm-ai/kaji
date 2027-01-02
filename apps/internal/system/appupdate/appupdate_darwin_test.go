//go:build !ios

package appupdate

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const plist = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>ai.yldm.kaji.updatetest</string>
<key>CFBundleExecutable</key><string>updatetest</string>
<key>CFBundlePackageType</key><string>APPL</string>
<key>CFBundleShortVersionString</key><string>VERSION</string>
<key>LSUIElement</key><true/>
</dict></plist>`

// TestAMacGoesBack updates a real, signed app on this Mac, in place of NSGo's helper, which swaps the bundle once the app has quit. One new version works, and one crashes. A program that runs from the bundle, as the daemon does, goes on through both.
func TestAMacGoesBack(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home, log := filepath.Join(dir, "home"), filepath.Join(dir, "log")
	must := func(name string, args ...string) {
		t.Helper()
		if out, err := exec.Command(name, args...).CombinedOutput(); err != nil {
			t.Fatalf("%s %v: %v\n%s", name, args, err, out)
		}
	}
	build := func(bundle, version, does string) {
		t.Helper()
		macOS := filepath.Join(bundle, "Contents", "MacOS")
		if err := os.MkdirAll(macOS, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(bundle, "Contents", "Info.plist"), []byte(strings.Replace(plist, "VERSION", version, 1)), 0o644); err != nil {
			t.Fatal(err)
		}
		must("go", "build", "-ldflags", "-X main.version="+version+" -X main.does="+does+" -X main.home="+home+" -X main.log="+log, "-o", filepath.Join(macOS, "updatetest"), "./testdata/app")
		must("/bin/cp", "/bin/sleep", filepath.Join(macOS, "kaji-cli"))
		must("/usr/bin/codesign", "--force", "--sign", "-", filepath.Join(macOS, "kaji-cli"))
		must("/usr/bin/codesign", "--force", "--sign", "-", bundle)
	}
	logged := func() string { data, _ := os.ReadFile(log); return strings.Join(strings.Fields(string(data)), " ") }
	wait := func(what string, done func() bool) {
		t.Helper()
		// macOS checks each new app before it starts, which took over 30 s on a busy Mac.
		const limit = 2 * time.Minute
		for deadline := time.Now().Add(limit); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
			if done() {
				return
			}
		}
		t.Fatalf("no %s within %v: %s", what, limit, logged())
	}
	version := func(bundle string) string {
		v, err := property(filepath.Join(bundle, "Contents"), "CFBundleShortVersionString")
		if err != nil {
			t.Fatal(err)
		}
		return v
	}

	bundle := filepath.Join(dir, "Update Test.app")
	exe := filepath.Join(bundle, "Contents", "MacOS", "updatetest")
	build(bundle, "1", "work")
	t.Cleanup(func() { system{}.end(exe) })
	s, err := Open(home, "ai.yldm.kaji.updatetest")
	if err != nil {
		t.Fatal(err)
	}
	daemon := exec.Command(filepath.Join(bundle, "Contents", "MacOS", "kaji-cli"), "300")
	if err := daemon.Start(); err != nil {
		t.Fatal(err)
	}
	gone := make(chan error, 1)
	go func() { gone <- daemon.Wait() }()
	t.Cleanup(func() { _ = daemon.Process.Kill() })

	// update runs the installed version, which prepares the next and quits, and swaps that in.
	update := func(version, does string) {
		t.Helper()
		next := filepath.Join(dir, "next-"+version, "Update Test.app")
		build(next, version, does)
		must(exe, "update", version)
		if err := os.Rename(filepath.Join(bundle, "Contents"), filepath.Join(dir, "swapped-"+version)); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(filepath.Join(next, "Contents"), filepath.Join(bundle, "Contents")); err != nil {
			t.Fatal(err)
		}
		must("/usr/bin/open", bundle)
	}

	t.Logf("installed: %s", version(bundle))
	update("2", "work")
	wait("update to 2", func() bool { o, ok := s.Last(); return ok && o.To == "2" && o.Failed == "" })
	if v := version(bundle); v != "2" {
		t.Fatalf("version %s", v)
	}
	t.Logf("after an update that works: %s", version(bundle))
	system{}.end(exe)

	update("3", "crash")
	wait("way back from 3", func() bool { return s.Failed("3") && strings.Count(logged(), "start 2") == 3 })
	if v := version(bundle); v != "2" {
		t.Fatalf("version %s", v)
	}
	must("/usr/bin/codesign", "--verify", "--deep", "--strict", bundle)
	t.Logf("after an update that crashes: %s, %s", version(bundle), logged())
	select {
	case err := <-gone:
		t.Fatalf("the daemon ended: %v", err)
	default:
	}
}
