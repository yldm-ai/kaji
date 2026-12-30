//go:build !js && !ios && !android && !windows

package appupdate

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/system/control"
)

// Supported reports whether updates are watched here. NSGo keeps the old version nowhere, and only a Mac's app is a folder that can go back whole.
const Supported = runtime.GOOS == "darwin"

// copyTree copies the folder from to to, which must not exist, with everything that its signature covers. On APFS the copy shares its blocks with the original, so it takes a moment and no space.
func copyTree(from, to string) error {
	if runtime.GOOS == "darwin" {
		if exec.Command("/bin/cp", "-c", "-R", "-p", from, to).Run() == nil {
			return nil
		}
		if err := os.RemoveAll(to); err != nil {
			return err
		}
		return run("/usr/bin/ditto", from, to)
	}
	return run("cp", "-R", "-p", from, to)
}

func run(name string, args ...string) error {
	if out, err := exec.Command(name, args...).CombinedOutput(); err != nil {
		return fmt.Errorf("%s: %w: %s", filepath.Base(name), err, strings.TrimSpace(string(out)))
	}
	return nil
}

// startDetached starts a program that goes on when this one ends.
func startDetached(program string, args ...string) error {
	cmd := exec.Command(program, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

// system is the Mac that the watcher runs on.
type system struct{}

func (system) alive(pid int) bool { return control.ProcessAlive(pid) }

func property(contents, key string) (string, error) {
	out, err := exec.Command("/usr/bin/plutil", "-extract", key, "raw", "-o", "-", filepath.Join(contents, "Info.plist")).Output()
	if err != nil {
		return "", fmt.Errorf("%s of %s: %w", key, contents, err)
	}
	return strings.TrimSpace(string(out)), nil
}

func (system) verify(contents, bundle string) error {
	kept, err := property(contents, "CFBundleIdentifier")
	if err != nil {
		return err
	}
	// A bundle that lost its Info.plist is one more reason to go back.
	if now, err := property(filepath.Join(bundle, "Contents"), "CFBundleIdentifier"); err == nil && now != kept {
		return errors.New("it is another app")
	}
	return run("/usr/bin/codesign", "--verify", "--deep", "--strict", filepath.Dir(contents))
}

func (system) end(exe string) {
	out, err := exec.Command("/bin/ps", "-axo", "pid=,comm=").Output()
	if err != nil {
		return
	}
	var pids []int
	for line := range strings.Lines(string(out)) {
		first, comm, _ := strings.Cut(strings.TrimSpace(line), " ")
		if pid, err := strconv.Atoi(first); err == nil && strings.TrimSpace(comm) == exe {
			pids = append(pids, pid)
			_ = syscall.Kill(pid, syscall.SIGTERM)
		}
	}
	for range 50 {
		running := false
		for _, pid := range pids {
			running = running || control.ProcessAlive(pid)
		}
		if !running {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	for _, pid := range pids {
		_ = syscall.Kill(pid, syscall.SIGKILL)
	}
}

func (system) open(bundle string) error { return run("/usr/bin/open", bundle) }
