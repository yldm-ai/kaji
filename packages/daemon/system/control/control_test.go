//go:build unix && !ios && !android

// The package is external because the server depends on control.
package control_test

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/daemontest"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/daemon/system/control"
)

const helperEnv = "KAJI_CONTROL_TEST_DAEMON"

// TestMain lets the test binary stand in for `kaji daemon run --home <home>`.
func TestMain(m *testing.M) {
	daemontest.EndWithTests()
	// The helper daemons inherit these, so they neither probe the coding agent CLIs installed on this machine for model catalogs nor pick one to name workspaces and sessions.
	_ = os.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	_ = os.Setenv("KAJI_METADATA_GENERATION", "manual")
	if os.Getenv(helperEnv) == "1" {
		os.Exit(runHelperDaemon(os.Args[1:]))
	}
	os.Exit(daemontest.Run(m))
}

func runHelperDaemon(args []string) int {
	if len(args) < 2 || args[0] != "daemon" || args[1] != "run" {
		return 2
	}
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	home := fs.String("home", "", "")
	listen := fs.String("listen", "127.0.0.1:0", "")
	if err := fs.Parse(args[2:]); err != nil {
		return 2
	}
	d, err := server.Start(server.Options{HomeDir: *home, ListenAddr: *listen})
	if err != nil {
		os.Stderr.WriteString(err.Error() + "\n")
		return 1
	}
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM, syscall.SIGINT)
	<-sig
	d.Close()
	return 0
}

func helperStart(t *testing.T, home string, extra ...string) control.StartResult {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	res, err := control.Start(control.StartOptions{
		Home:    home,
		Binary:  exe,
		Args:    append([]string{"--listen", "127.0.0.1:0"}, extra...),
		Env:     append(os.Environ(), helperEnv+"=1"),
		Timeout: 30 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestStartFindStop(t *testing.T) {
	home := t.TempDir()
	if _, ok, err := control.Find(home); err != nil || ok {
		t.Fatalf("fresh home should have no daemon: ok=%v err=%v", ok, err)
	}

	res := helperStart(t, home)
	t.Cleanup(func() { _, _ = control.Stop(home, control.StopOptions{Force: true}) })
	if !res.Spawned || !res.Instance.Healthy || res.Instance.PID == os.Getpid() {
		t.Fatalf("unexpected start result %+v", res)
	}

	again := helperStart(t, home)
	if again.Spawned || again.Instance.PID != res.Instance.PID {
		t.Fatalf("second start should reuse the running daemon: %+v", again)
	}

	inst, ok, err := control.Find(home)
	if err != nil || !ok || !inst.Healthy || inst.PID != res.Instance.PID {
		t.Fatalf("find = %+v %v %v", inst, ok, err)
	}

	// A failing shutdown RPC falls back to SIGTERM.
	stopped, err := control.Stop(home, control.StopOptions{
		Timeout: 10 * time.Second,
		RequestShutdown: func(context.Context, control.Instance) error {
			return errors.New("rpc unavailable")
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if stopped.Action != "stopped" || stopped.PID != res.Instance.PID {
		t.Fatalf("unexpected stop result %+v", stopped)
	}
	if control.ProcessAlive(res.Instance.PID) {
		t.Fatal("daemon process still alive after stop")
	}
	if notRunning, err := control.Stop(home, control.StopOptions{}); err != nil || notRunning.Action != "not_running" {
		t.Fatalf("second stop = %+v %v", notRunning, err)
	}
}

func TestStopOnAHomeWhoseConfigIsRefused(t *testing.T) {
	home := t.TempDir()
	res := helperStart(t, home)
	t.Cleanup(func() { _, _ = control.Stop(home, control.StopOptions{Force: true}) })
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte("session_max_cost_usd: [\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := control.Start(control.StartOptions{Home: home, Binary: os.Args[0]}); err == nil {
		t.Fatal("start accepted a config that cannot be read")
	}
	if inst, ok, err := control.Find(home); err != nil || !ok || inst.PID != res.Instance.PID {
		t.Fatalf("find = %+v %v %v", inst, ok, err)
	}
	if stopped, err := control.Stop(home, control.StopOptions{Timeout: 10 * time.Second}); err != nil || stopped.Action != "stopped" {
		t.Fatalf("stop = %+v %v", stopped, err)
	}
}

func TestDaemonSavesTheConfigOfAnEarlierVersionWithPresentNames(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, "config.yaml")
	if err := os.WriteFile(path, []byte("agent_computer_use: false\nagent_max_cost_usd: 5\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = control.Stop(home, control.StopOptions{Force: true}) })
	helperStart(t, home)
	b, err := os.ReadFile(path)
	if err != nil || strings.Contains(string(b), "agent_max_cost_usd") || !strings.Contains(string(b), "session_max_cost_usd: 5") {
		t.Fatalf("config = %q, %v", b, err)
	}
}

func TestStartReportsEarlyExit(t *testing.T) {
	home := t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	_, err = control.Start(control.StartOptions{
		Home:    home,
		Binary:  exe,
		Args:    []string{"--bogus-flag"},
		Env:     append(os.Environ(), helperEnv+"=1"),
		Timeout: 10 * time.Second,
	})
	if err == nil {
		t.Fatal("expected a startup failure")
	}
}

func TestStartEndsALateDaemon(t *testing.T) {
	dir := t.TempDir()
	late := filepath.Join(dir, "late")
	if err := os.WriteFile(late, []byte("#!/bin/sh\necho $$ > '"+dir+"/pid'\nexec sleep 60\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	pid := func() (n int) {
		data, _ := os.ReadFile(filepath.Join(dir, "pid"))
		n, _ = strconv.Atoi(strings.TrimSpace(string(data)))
		return n
	}
	for _, end := range []bool{false, true} {
		_, err := control.Start(control.StartOptions{Home: t.TempDir(), Binary: late, Timeout: 2 * time.Second, EndLate: end})
		if err == nil || !strings.Contains(err.Error(), "not ready within") {
			t.Fatalf("start a daemon that never gets ready: %v", err)
		}
		p := pid()
		if p == 0 {
			t.Fatal("the program did not run")
		}
		if alive := control.ProcessAlive(p); alive == end {
			t.Errorf("EndLate %v left the process alive: %v", end, alive)
		}
		var going *control.LateError
		if errors.As(err, &going) == end {
			t.Errorf("EndLate %v returned %#v", end, err)
		}
		if going != nil {
			going.End()
			going.End()
			if going.PID != p || control.ProcessAlive(p) {
				t.Errorf("the late daemon %d of %d still runs", going.PID, p)
			}
		}
		_ = syscall.Kill(p, syscall.SIGKILL)
		_ = os.Remove(filepath.Join(dir, "pid"))
	}
}

func TestStartGivesUp(t *testing.T) {
	dir := t.TempDir()
	slow, started := filepath.Join(dir, "slow"), filepath.Join(dir, "pid")
	if err := os.WriteFile(slow, []byte("#!/bin/sh\ntrap '' TERM\necho $$ > '"+started+"'\nwhile :; do sleep 1; done\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := control.Start(control.StartOptions{Home: t.TempDir(), Binary: slow, GiveUp: func() bool { return true }}); !errors.Is(err, control.ErrGivenUp) {
		t.Fatalf("a start given up before it began: %v", err)
	}
	if _, err := os.Stat(started); err == nil {
		t.Fatal("the program ran")
	}
	pid := 0
	giveUp := func() bool {
		data, _ := os.ReadFile(started)
		pid, _ = strconv.Atoi(strings.TrimSpace(string(data)))
		return pid != 0
	}
	if _, err := control.Start(control.StartOptions{Home: t.TempDir(), Binary: slow, Timeout: 20 * time.Second, GiveUp: giveUp}); !errors.Is(err, control.ErrGivenUp) {
		t.Fatalf("a start given up: %v", err)
	}
	if control.ProcessAlive(pid) {
		_ = syscall.Kill(pid, syscall.SIGKILL)
		t.Fatal("the program still runs, although it only ignores the request to end")
	}
}

func TestFindWaitsForATakeoverThatBeginsWhileItAsks(t *testing.T) {
	home := t.TempDir()
	mgr, err := config.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	var asked atomic.Int32
	rec := config.PIDRecord{PID: os.Getpid(), ServerID: mgr.ServerID(), Version: "1", StartedAt: time.Now()}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		switch asked.Add(1) {
		case 1:
			mgr.MarkReplacing(os.Getpid())
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		case 2:
			next := rec
			next.Version, next.StartedAt = "2", rec.StartedAt.Add(time.Second)
			_ = mgr.WritePID(next)
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok", "serverId": rec.ServerID})
	}))
	t.Cleanup(srv.Close)
	rec.ListenAddr = srv.Listener.Addr().String()
	if err := mgr.WritePID(rec); err != nil {
		t.Fatal(err)
	}
	if inst, ok, err := control.Find(home); err != nil || !ok || !inst.Healthy || inst.Version != "2" {
		t.Fatalf("found %+v, %v, %v", inst, ok, err)
	}
}

func TestStopWillNotSignalUnresponsivePIDWithoutForce(t *testing.T) {
	home := t.TempDir()
	mgr, err := config.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	// An unrelated process that happens to hold the PID of a crashed daemon.
	other := exec.Command("sleep", "30")
	if err := other.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan struct{})
	go func() {
		_ = other.Wait()
		close(exited)
	}()
	t.Cleanup(func() {
		_ = other.Process.Kill()
		<-exited
	})
	if err := mgr.WritePID(config.PIDRecord{PID: other.Process.Pid, ListenAddr: "127.0.0.1:1", StartedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if _, err := control.Stop(home, control.StopOptions{Timeout: time.Second}); !errors.Is(err, control.ErrUnresponsive) {
		t.Fatalf("expected control.ErrUnresponsive, got %v", err)
	}
	select {
	case <-exited:
		t.Fatal("Stop signalled a process that never answered /health")
	case <-time.After(300 * time.Millisecond):
	}
}

func TestWebUIArgs(t *testing.T) {
	build, empty, gone := t.TempDir(), t.TempDir(), filepath.Join(t.TempDir(), "gone")
	if err := os.WriteFile(filepath.Join(build, "index.html"), []byte("<head></head>"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		rec  config.PIDRecord
		want []string
		says string
	}{
		{"a daemon that says nothing, as an older one", config.PIDRecord{}, nil, ""},
		{"the app it has or fetches", config.PIDRecord{WebUI: true}, []string{"--web-ui"}, ""},
		{"a folder with a web build", config.PIDRecord{WebUIDir: build}, []string{"--web-ui-dir", build}, ""},
		{"a folder without a web build", config.PIDRecord{WebUIDir: empty}, nil, empty},
		{"a folder that is gone", config.PIDRecord{WebUIDir: gone}, nil, gone},
	} {
		got, err := control.Instance{PIDRecord: c.rec}.WebUIArgs()
		if !slices.Equal(got, c.want) || (err != nil) != (c.says != "") || err != nil && !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %q, %v; want %q and an error with %q", c.name, got, err, c.want, c.says)
		}
	}
}
