//go:build unix && !ios && !android

package daemoncmd

import (
	"context"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"testing/fstest"
	"time"

	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/daemon/daemontest"
	"github.com/yldm-ai/kaji/packages/daemon/release/devrelease"
	"github.com/yldm-ai/kaji/packages/daemon/release/webui"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/daemon/system/control"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
)

const (
	swapHelperEnv       = "SWAP_TEST_HELPER_DAEMON"
	swapHelperScriptEnv = "SWAP_TEST_HELPER_SCRIPT"
)

func TestMain(m *testing.M) {
	daemontest.EndWithTests()
	// ssh runs this binary to ask its question. Without this it would run all tests instead, among them the one that starts ssh, and so on without an end.
	if sshtunnel.AnswerSSH() {
		return
	}
	if os.Getenv(standaloneHelperEnv) == "1" && len(os.Args) > 2 {
		os.Exit(runStandaloneHelper(os.Args[1:]))
	}
	if filepath.Base(os.Args[0]) == "launchctl" && len(os.Args) > 1 {
		os.Exit(runFakeLaunchctl(os.Args[1:]))
	}
	if os.Getenv(launchdDirEnv) != "" && len(os.Args) > 2 && os.Args[1] == "daemon" && os.Args[2] == "start" {
		os.Exit(runDaemonStartHelper(os.Args[3:]))
	}
	if os.Getenv(swapHelperEnv) == "1" && len(os.Args) > 2 && os.Args[1] == "daemon" && os.Args[2] == "run" {
		os.Exit(runSwapHelperDaemon(os.Args[3:]))
	}
	if version := os.Getenv(forwardHelperEnv); version != "" {
		os.Exit(runForwardHelper(version, os.Args[1:]))
	}
	if binary := os.Getenv(renewHelperEnv); binary != "" {
		os.Exit(runRenewHelper(binary))
	}
	os.Exit(daemontest.Run(m))
}

func runSwapHelperDaemon(args []string) int {
	exe := os.Args[0]
	if script := os.Getenv(swapHelperScriptEnv); script != "" {
		exe = script
		server.ExecutableSHA256 = sync.OnceValues(func() (string, error) {
			return devrelease.Digest(script)
		})
	}
	ver := strings.TrimPrefix(filepath.Base(exe), "kaji-")
	if ver == "broken" {
		return 3
	}
	server.Version = ver
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	home := fs.String("home", "", "")
	listen := fs.String("listen", "127.0.0.1:0", "")
	desktopManaged := fs.Bool("desktop-managed", false, "")
	serviceManaged := fs.Bool("service-managed", false, "")
	webUI := fs.Bool("web-ui", false, "")
	webUIDir := fs.String("web-ui-dir", "", "")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if session := os.Getenv(launchdSessionEnv); session != "" {
		_ = os.WriteFile(filepath.Join(*home, "started-in"), []byte(session+"|"+os.Getenv("SSH_AUTH_SOCK")+"|"+os.Getenv("SHOP_NAME")), 0o600)
	}
	var web http.Handler
	if *webUIDir != "" {
		assets, err := webui.Dir(*webUIDir)
		if err != nil {
			return 1
		}
		web = webui.Handler(assets)
	} else if *webUI {
		web = webui.Handler(fstest.MapFS{"index.html": {Data: []byte("<head></head>app of the binary")}})
	}
	intents := make(chan server.LifecycleIntent, 1)
	d, err := server.Start(server.Options{
		WebUIHandler:   web,
		WebUIDir:       *webUIDir,
		HomeDir:        *home,
		ListenAddr:     *listen,
		DesktopManaged: *desktopManaged,
		ServiceManaged: *serviceManaged,
		OnLifecycle: func(in server.LifecycleIntent) {
			select {
			case intents <- in:
			default:
			}
		},
	})
	if err != nil {
		os.Stderr.WriteString(err.Error() + "\n")
		return 1
	}
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM, syscall.SIGINT)
	select {
	case <-sig:
		d.Close()
	case <-intents:
	}
	return 0
}

// writeTestHelperScript writes a tiny executable wrapper around the test binary so each version has distinct bytes and SHA-256 without copying the 130+ MB test binary.
func writeTestHelperScript(t *testing.T, dir, name string) string {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dstPath := filepath.Join(dir, name)
	quotedSelf := "'" + strings.ReplaceAll(self, "'", `'\''`) + "'"
	script := fmt.Sprintf("#!/bin/sh\n# %s\nexport %s=\"$0\"\nexec %s \"$@\"\n", name, swapHelperScriptEnv, quotedSelf)
	if err := os.WriteFile(dstPath, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return dstPath
}

func makeSwapTestBinaries(t *testing.T) (v1, v2, broken string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv(swapHelperEnv, "1")
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	t.Setenv("KAJI_METADATA_GENERATION", "manual")
	v1 = writeTestHelperScript(t, dir, "kaji-0.1.0")
	v2 = writeTestHelperScript(t, dir, "kaji-0.2.0")
	broken = filepath.Join(dir, "kaji-broken")
	if err := os.WriteFile(broken, []byte("#!/bin/sh\nexit 3\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return v1, v2, broken
}

func TestSwapDaemonHotSwapAndRollback(t *testing.T) {
	v1, v2, broken := makeSwapTestBinaries(t)
	// SwapDaemon rollback restarts inst.Executable (read from /proc/<pid>/exe), so v2 must be a direct link (or copy across filesystems) to the test binary rather than a shell wrapper; v1 stays a wrapper so the two have distinct hashes with zero copies on the same filesystem.
	if self, err := os.Executable(); err == nil {
		_ = os.Remove(v2)
		if err := os.Link(self, v2); err != nil {
			src, openErr := os.Open(self)
			if openErr != nil {
				t.Fatal(openErr)
			}
			dst, createErr := os.OpenFile(v2, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
			if createErr != nil {
				_ = src.Close()
				t.Fatal(createErr)
			}
			_, copyErr := io.Copy(dst, src)
			_ = src.Close()
			if closeErr := dst.Close(); copyErr != nil || closeErr != nil {
				t.Fatalf("copy v2: %v / %v", copyErr, closeErr)
			}
		}
	}
	home := t.TempDir()
	t.Cleanup(func() { _, _ = control.Stop(home, control.StopOptions{Timeout: 5 * time.Second, Force: true}) })

	start1, err := control.Start(control.StartOptions{
		Home:    home,
		Binary:  v1,
		Args:    []string{"--listen", "127.0.0.1:0", "--desktop-managed"},
		Timeout: 20 * time.Second,
	})
	if err != nil {
		t.Fatalf("start v1: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	// Hot-swap v1 -> v2 (runs ProbeBinary + Freeze + keepTerminals shutdown + same-addr restart).
	res, err := SwapDaemon(ctx, SwapOptions{
		Home:    home,
		Binary:  v2,
		Timeout: 20 * time.Second,
	})
	if err != nil {
		t.Fatalf("SwapDaemon v2: %v", err)
	}
	if res.Action != "swapped" || res.Version != "0.2.0" || res.Listen != start1.Instance.ListenAddr || res.PID == start1.Instance.PID {
		t.Fatalf("unexpected swap result: %+v (v1=%+v)", res, start1.Instance)
	}
	if active := devrelease.ActiveDaemonBinary(home); active != v2 {
		t.Fatalf("ActiveDaemonBinary = %q, want %q", active, v2)
	}
	inst, ok, err := control.Find(home)
	if err != nil || !ok || !inst.Healthy || !inst.DesktopManaged || inst.Version != "0.2.0" {
		t.Fatalf("running after swap: %+v ok=%v err=%v", inst, ok, err)
	}

	// Swap to broken binary with SkipProbe=true triggers automatic rollback to v2 and reverts selected.json.
	rbRes, rbErr := SwapDaemon(ctx, SwapOptions{
		Home:      home,
		Binary:    broken,
		SkipProbe: true,
		Timeout:   20 * time.Second,
	})
	if rbErr == nil || !rbRes.RolledBack || rbRes.Version != "0.2.0" {
		t.Fatalf("expected rollback error, got res=%+v err=%v", rbRes, rbErr)
	}
	afterRB, ok, err := control.Find(home)
	if err != nil || !ok || !afterRB.Healthy || afterRB.Version != "0.2.0" || afterRB.ListenAddr != start1.Instance.ListenAddr {
		t.Fatalf("after rollback: %+v ok=%v err=%v", afterRB, ok, err)
	}
	if active := devrelease.ActiveDaemonBinary(home); active != v2 {
		t.Fatalf("selected.json not reverted on rollback: got %q, want %q", active, v2)
	}
	if got := pinnedBinary(home, afterRB); got != v2 {
		t.Fatalf("pinned binary %q, want %q", got, v2)
	}
	if b, ok := HomeBuild(ctx, home); !ok || b.Version != "0.2.0" {
		t.Fatalf("home build = %+v, %v", b, ok)
	}

	// The CLI of the desktop app replaces a pinned one without being pinned, and a failed start brings the pin back.
	if res, err := SwapDaemon(ctx, SwapOptions{Home: home, Binary: broken, Bundled: true, SkipProbe: true, Timeout: 20 * time.Second}); err == nil || !res.RolledBack {
		t.Fatalf("broken bundled CLI: %+v, %v", res, err)
	}
	if active := devrelease.ActiveDaemonBinary(home); active != v2 {
		t.Fatalf("pin after a failed return to the bundled CLI: %q, want %q", active, v2)
	}
	bundled, err := SwapDaemon(ctx, SwapOptions{Home: home, Binary: v1, Bundled: true, Timeout: 20 * time.Second})
	if err != nil || bundled.Action != "swapped" || bundled.Version != "0.1.0" || bundled.Listen != start1.Instance.ListenAddr {
		t.Fatalf("bundled swap: %+v, %v", bundled, err)
	}
	if sel, err := devrelease.LoadDaemonSelection(home); err != nil || sel != (devrelease.DaemonSelection{}) {
		t.Fatalf("selection after a bundled swap: %+v, %v", sel, err)
	}

	// A pin on the bundled CLI itself is cleared without a restart.
	sum, err := devrelease.Digest(v1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := devrelease.SelectDaemon(home, devrelease.DaemonTarget{Binary: v1, SHA256: sum, Version: "0.1.0"}); err != nil {
		t.Fatal(err)
	}
	same, err := SwapDaemon(ctx, SwapOptions{Home: home, Binary: v1, Bundled: true, Timeout: 20 * time.Second})
	if err != nil || same.Action != "already_running" || same.PID != bundled.PID {
		t.Fatalf("bundled swap to the running CLI: %+v, %v", same, err)
	}
	if sel, err := devrelease.LoadDaemonSelection(home); err != nil || sel != (devrelease.DaemonSelection{}) {
		t.Fatalf("selection after clearing: %+v, %v", sel, err)
	}
}

func TestSwapKeepsTheWebApp(t *testing.T) {
	v1, v2, _ := makeSwapTestBinaries(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<head></head>from the folder"), 0o644); err != nil {
		t.Fatal(err)
	}
	// A daemon that serves no app answers with a page of its own.
	page := func(addr string) string {
		t.Helper()
		res, err := http.Get("http://" + addr + "/")
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	for _, c := range []struct {
		name, want string
		flags      []string
	}{
		{"a folder", "from the folder", []string{"--web-ui-dir", dir}},
		{"the build in the binary", "app of the binary", []string{"--web-ui"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			home := t.TempDir()
			t.Cleanup(func() { _, _ = control.Stop(home, control.StopOptions{Timeout: 5 * time.Second, Force: true}) })
			started, err := control.Start(control.StartOptions{Home: home, Binary: v1, Args: append([]string{"--listen", "127.0.0.1:0"}, c.flags...), Timeout: 20 * time.Second})
			if err != nil {
				t.Fatal(err)
			}
			if got := page(started.Instance.ListenAddr); !strings.Contains(got, c.want) {
				t.Fatalf("before the swap: %s", got)
			}
			res, err := SwapDaemon(t.Context(), SwapOptions{Home: home, Binary: v2, Timeout: 20 * time.Second})
			if err != nil || res.Action != "swapped" {
				t.Fatalf("swap: %+v, %v", res, err)
			}
			if got := page(res.Listen); !strings.Contains(got, c.want) {
				t.Fatalf("the web app is gone after the swap: %s", got)
			}
		})
	}
}

// TestSwapOfAServiceDaemon swaps a daemon with the mark of a service. The one that the service runs goes on in its process. Otherwise the next one starts beside the service and must not have the mark.
func TestSwapOfAServiceDaemon(t *testing.T) {
	base, _, _ := makeSwapTestBinaries(t)
	t.Setenv(standaloneHelperEnv, "1")
	dir := filepath.Dir(base)
	first := writeTestHelperScript(t, dir, "kaji-0.1.0.0")
	// It has no `kaji daemon rehearse`, as a build from before the daemon replaced itself.
	old := writeTestHelperScript(t, dir, "kaji-0.2.5.0")
	script, err := os.ReadFile(old)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(old, []byte(strings.Replace(string(script), "exec ", "[ \"$2\" != rehearse ] || exit 1\nexec ", 1)), 0o755); err != nil {
		t.Fatal(err)
	}
	runs := runsAsService
	t.Cleanup(func() { runsAsService = runs })
	for _, c := range []struct {
		name, binary string
		service      bool
		// stays is that the process and its mark do, and fails that the build cannot start.
		stays, fails bool
	}{
		{"the service runs it", writeTestHelperScript(t, dir, "kaji-0.2.0.0"), true, true, false},
		{"a build that cannot start", writeTestHelperScript(t, dir, "kaji-0.8.0.0"), true, true, true},
		{"a build that cannot take over", old, true, false, false},
		{"the mark is wrong already", writeTestHelperScript(t, dir, "kaji-0.3.0.0"), false, false, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			runsAsService = func(string) bool { return c.service }
			home := t.TempDir()
			t.Cleanup(func() { _, _ = control.Stop(home, control.StopOptions{Timeout: 20 * time.Second, Force: true}) })
			started, err := control.Start(control.StartOptions{Home: home, Binary: first, Args: []string{"--listen", "127.0.0.1:0", "--service-managed"}, Timeout: time.Minute})
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			res, err := SwapDaemon(ctx, SwapOptions{Home: home, Binary: c.binary, SkipProbe: true, Target: devrelease.DaemonTarget{Version: strings.TrimPrefix(filepath.Base(c.binary), "kaji-")}, Timeout: time.Minute})
			if (err != nil) != c.fails {
				t.Fatalf("swap: %+v, %v", res, err)
			}
			want, selected := strings.TrimPrefix(filepath.Base(c.binary), "kaji-"), c.binary
			if c.fails {
				want, selected = "0.1.0.0", ""
			}
			inst, ok, err := control.Find(home)
			if err != nil || !ok || !inst.Healthy || inst.Version != want || inst.ListenAddr != started.Instance.ListenAddr {
				t.Fatalf("after the swap: %+v, %v, %v; want %s", inst, ok, err, want)
			}
			if stays := inst.PID == started.Instance.PID; stays != c.stays || inst.ServiceManaged != c.stays {
				t.Errorf("same process %v, mark %v; want both %v", stays, inst.ServiceManaged, c.stays)
			}
			if got := devrelease.ActiveDaemonBinary(home); got != selected {
				t.Errorf("selected %q, want %q", got, selected)
			}
		})
	}
}

func TestStopWhenIdleLeavesABusyDaemonAlone(t *testing.T) {
	v1, _, _ := makeSwapTestBinaries(t)
	home := t.TempDir()
	prev := cmdutil.FlagHome
	cmdutil.FlagHome = home
	t.Cleanup(func() {
		cmdutil.FlagHome = prev
		_, _ = control.Stop(home, control.StopOptions{Timeout: 5 * time.Second, Force: true})
	})
	started, err := control.Start(control.StartOptions{Home: home, Binary: v1, Args: []string{"--listen", "127.0.0.1:0"}, Timeout: 20 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	cl, err := devrelease.Connect(ctx, home, started.Instance)
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	// The demo provider's turn runs in the daemon and waits at its permission prompt.
	a, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}, Prompt: "Run shell verification with permission"})
	if err != nil {
		t.Fatal(err)
	}
	stop := func() error {
		cmd := newDaemonStopCmd()
		cmd.SetArgs([]string{"--when-idle", "--keep-terminals"})
		cmd.SilenceErrors, cmd.SilenceUsage = true, true
		return cmd.ExecuteContext(ctx)
	}
	for {
		b, err := cl.DaemonBusy(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if b.Busy {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	// The SSH bootstrap script looks for these words.
	if err := stop(); err == nil || !strings.Contains(err.Error(), "daemon is busy") {
		t.Fatalf("stop while busy: %v", err)
	}
	if b, err := cl.DaemonBusy(ctx); err != nil || b.PreparingRestart {
		t.Fatalf("the daemon still holds new work: %+v, %v", b, err)
	}
	if err := cl.DeleteSession(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if err := stop(); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := control.Find(home); ok || err != nil {
		t.Fatalf("still running: %v, %v", ok, err)
	}
}

// $KAJI_HOST names the daemon a command acts on, so stop must not wait for this computer's instead, nor send the request of one to the other.
func TestStopReachesTheDaemonItMeans(t *testing.T) {
	v1, _, _ := makeSwapTestBinaries(t)
	home := t.TempDir()
	prevHome, prevChanged := cmdutil.FlagHome, cmdutil.RootFlagChanged
	cmdutil.FlagHome = home
	t.Cleanup(func() {
		cmdutil.FlagHome, cmdutil.RootFlagChanged = prevHome, prevChanged
		_, _ = control.Stop(home, control.StopOptions{Timeout: 5 * time.Second, Force: true})
	})
	local, err := control.Start(control.StartOptions{Home: home, Binary: v1, Args: []string{"--listen", "127.0.0.1:0"}, Timeout: 20 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	asked := make(chan server.LifecycleIntent, 1)
	remote, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", OnLifecycle: func(in server.LifecycleIntent) { asked <- in }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(remote.Close)
	t.Setenv("KAJI_HOME", "")
	t.Setenv("KAJI_HOST", remote.Addr())
	stop := func(args ...string) error {
		cmd := newDaemonStopCmd()
		cmd.SetArgs(args)
		cmd.SilenceErrors, cmd.SilenceUsage = true, true
		return cmd.ExecuteContext(t.Context())
	}

	// The connection the local path makes is to the daemon it found, whatever the environment says.
	cl, err := dialInstance(t.Context(), local.Instance)
	if err != nil {
		t.Fatal(err)
	}
	if id := cl.ServerInfo().ServerID; id != local.Instance.ServerID {
		t.Fatalf("connected to %s instead of the local daemon %s", id, local.Instance.ServerID)
	}
	cl.Close()

	for _, flag := range []string{"--force", "--when-idle"} {
		if err := stop(flag); err == nil || !strings.Contains(err.Error(), "local daemon") {
			t.Fatalf("stop %s with $KAJI_HOST: %v", flag, err)
		}
	}
	if err := stop(); err != nil {
		t.Fatalf("stop with $KAJI_HOST: %v", err)
	}
	select {
	case <-asked:
	case <-time.After(20 * time.Second):
		t.Fatal("the daemon of $KAJI_HOST was not asked to stop")
	}
	if inst, ok, err := control.Find(home); err != nil || !ok || inst.PID != local.Instance.PID {
		t.Fatalf("the local daemon was stopped: %+v %v %v", inst, ok, err)
	}

	cmdutil.RootFlagChanged = func(name string) bool { return name == "home" }
	if err := stop("--when-idle"); err != nil {
		t.Fatalf("stop --home with $KAJI_HOST: %v", err)
	}
	if _, ok, err := control.Find(home); ok || err != nil {
		t.Fatalf("the daemon of --home still runs: %v, %v", ok, err)
	}
}
