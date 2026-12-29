//go:build unix && !ios && !android

package rollout

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/devrelease"
	"github.com/yldm-ai/kaji/packages/daemon/selfupdate"
)

// A watch becomes what it rolled out, under the same PID and with the same arguments, and goes back from a version that does not run. The programs are real ones, and a loop here stands in for launchd and systemd, which start the same file again after a failure.
func TestAWatchBecomesWhatItRolledOut(t *testing.T) {
	bins, dir := t.TempDir(), t.TempDir()
	program := filepath.Join(t.TempDir(), "kaji")
	if err := os.MkdirAll(filepath.Join(dir, "offers"), 0o700); err != nil {
		t.Fatal(err)
	}
	build := func(version, fault string) Build {
		t.Helper()
		path := filepath.Join(bins, version)
		if out, err := exec.Command("go", "build", "-trimpath", "-ldflags", "-s -w -X main.version="+version+" -X main.fault="+fault, "-o", path, "./testdata/watch").CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		sum, err := devrelease.Digest(path)
		if err != nil {
			t.Fatal(err)
		}
		return Build{Version: version, Binaries: map[string]devrelease.PlatformBinary{hostPlatform: {Path: path, SHA256: sum}}}
	}
	merge := func(commit string, b Build) {
		t.Helper()
		b.Commit = commit
		if err := errors.Join(devrelease.WriteJSON(filepath.Join(dir, "offers", commit+".json"), b), os.WriteFile(filepath.Join(dir, "head.new"), []byte(commit), 0o600), os.Rename(filepath.Join(dir, "head.new"), filepath.Join(dir, "head"))); err != nil {
			t.Fatal(err)
		}
	}
	first := build("0.2.0.1", "")
	if err := copyFile(program, first.Binaries[hostPlatform].Path, filepath.Dir(program)); err != nil {
		t.Fatal(err)
	}
	merge("c0", first)

	logPath := filepath.Join(t.TempDir(), "log")
	logFile, err := os.Create(logPath)
	if err != nil {
		t.Fatal(err)
	}
	defer logFile.Close()
	pids, ended := make(chan int, 10), make(chan error, 1)
	go func() {
		for {
			cmd := exec.Command(program, dir, "--soak", "1s")
			cmd.Env = append(os.Environ(), "WATCH_PROGRAM="+program)
			cmd.Stderr = logFile
			if err := cmd.Start(); err != nil {
				ended <- err
				return
			}
			pids <- cmd.Process.Pid
			var exit *exec.ExitError
			if err := cmd.Wait(); !errors.As(err, &exit) || !exit.Exited() {
				ended <- err
				return
			}
		}
	}()
	text := func() string {
		data, _ := os.ReadFile(logPath)
		return string(data)
	}
	waitFor := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(time.Minute); !ok(); time.Sleep(10 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("%s did not happen:\n%s", what, text())
			}
		}
	}
	pid := <-pids
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
	// runs waits until version runs as pid and is no longer on trial.
	runs := func(version string) {
		t.Helper()
		line := fmt.Sprintf("%d %s: started %s --soak 1s\n", pid, version, dir)
		waitFor(version, func() bool { return strings.Contains(text(), line) && !LoadRenewal(dir).Trial })
	}
	done := func(commit string) {
		t.Helper()
		waitFor("the rollout of "+commit, func() bool {
			st, err := LoadState(dir)
			return err == nil && st.Rollout != nil && st.Rollout.Commit == commit && st.Rollout.Phase == PhaseDone
		})
	}
	holds := func(path string, b Build) {
		t.Helper()
		if sum, err := devrelease.Digest(path); err != nil || sum != b.Binaries[hostPlatform].SHA256 {
			t.Fatalf("%s is not %s: %v\n%s", path, b.Version, err, text())
		}
	}
	waitFor("the first look", func() bool { return strings.Contains(text(), "watching from c0") })

	second := build("0.2.0.2", "")
	merge("c2", second)
	runs("0.2.0.2")
	holds(program, second)
	holds(program+".previous", first)

	// What does not change the program, or is older, leaves it alone.
	merge("same3", build("0.2.0.3", ""))
	done("same3")
	merge("c3", first)
	done("c3")
	// So does a version that is not what it should be, or cannot do what this watch does.
	for i, fault := range []string{"version", "rehearsal"} {
		commit, version := "bad"+strconv.Itoa(i), "0.2.0."+strconv.Itoa(4+i)
		merge(commit, build(version, fault))
		waitFor("the end of "+version, func() bool { st := LoadRenewal(dir); return st.To == version && st.Error != "" && !st.Trial })
	}
	if st := LoadRenewal(dir); st.From != "0.2.0.2" || !strings.Contains(st.Error, "does not know the config") {
		t.Fatalf("%+v", st)
	}
	holds(program, second)

	// One that fails at the start goes back by itself.
	merge("bad2", build("0.2.0.6", "error"))
	waitFor("the way back", func() bool { return strings.Count(text(), fmt.Sprintf("%d 0.2.0.2: started", pid)) == 2 })
	holds(program, second)
	if st := LoadRenewal(dir); st.To != "0.2.0.6" || st.Trial || !strings.Contains(st.Error, "cannot reach its hosts") {
		t.Fatalf("%+v", st)
	}
	if n := strings.Count(text(), " 0.2.0.6: started"); n != 1 || len(pids) != 0 {
		t.Fatalf("0.2.0.6 started %d times, the service %d times more:\n%s", n, len(pids), text())
	}
	// One that crashes is started again by the service, and then goes back.
	merge("bad3", build("0.2.0.7", "crash"))
	pid = <-pids
	waitFor("the way back after a crash", func() bool { return strings.Contains(text(), fmt.Sprintf("%d 0.2.0.2: started", pid)) })
	holds(program, second)
	time.Sleep(200 * time.Millisecond)
	if n := strings.Count(text(), " 0.2.0.7: started"); n != 2 {
		t.Fatalf("0.2.0.7 started %d times:\n%s", n, text())
	}
	// The next one that works takes over.
	last := build("0.2.0.8", "")
	merge("c8", last)
	runs("0.2.0.8")
	holds(program, last)
	holds(program+".previous", second)

	if err := syscall.Kill(pid, syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if err := <-ended; err != nil || len(pids) != 0 {
		t.Fatalf("a stop: %v\n%s", err, text())
	}
	if left, _ := filepath.Glob(program + ".new"); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
	if bytes.Contains([]byte(text()), []byte("panic")) {
		t.Error(text())
	}
}

// A restart of the computer in the first minute ends the watch too, and is no crash of its new version.
func TestARestartOfTheComputerIsNoCrashOfAWatch(t *testing.T) {
	dir := t.TempDir()
	r := &Renewal{Dir: dir, Version: "0.2.0.2", Log: t.Logf, Trial: time.Millisecond}
	r.st = RenewalState{From: "0.2.0.1", To: "0.2.0.2", Program: filepath.Join(dir, "kaji"), Previous: filepath.Join(dir, "kaji.previous"), Trial: true, Boot: "the boot before"}
	if err := errors.Join(r.save(), os.WriteFile(r.st.Program, []byte("new"), 0o700), os.WriteFile(r.st.Previous, []byte("old"), 0o700)); err != nil {
		t.Fatal(err)
	}
	r.Open()
	if st := LoadRenewal(dir); !r.renewed || !st.Trial || st.Boot != selfupdate.BootID() {
		t.Fatalf("not on trial any more: %+v", st)
	}
	r.Begin()
	for end := time.Now().Add(10 * time.Second); LoadRenewal(dir).Trial; time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the trial does not end")
		}
	}
	data, err := os.ReadFile(filepath.Join(dir, "kaji"))
	if st := LoadRenewal(dir); err != nil || st.Error != "" || string(data) != "new" {
		t.Errorf("%+v, the program is %q, %v", st, data, err)
	}
	// Without a restart it is one: the watch goes back, which the test above does with real programs.
	for _, boot := range []string{"", selfupdate.BootID()} {
		r := &Renewal{Dir: dir, Version: "0.2.0.2", Log: t.Logf}
		r.st = RenewalState{To: "0.2.0.2", Trial: true, Boot: boot}
		if err := r.save(); err != nil {
			t.Fatal(err)
		}
		if r.Open(); r.renewed {
			t.Errorf("a crash in the boot %q passes for a restart", boot)
		}
	}
}
