//go:build unix && !ios && !android

package daemoncmd

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/apps/cli/internal/toolcmd"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/release/devrelease"
	"github.com/yldm-ai/kaji/packages/daemon/release/selfupdate"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/daemon/system/control"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const standaloneHelperEnv = "STANDALONE_TEST_HELPER_DAEMON"

// heldLock keeps the lock of a home, which ends when nothing refers to it.
var heldLock *config.InstanceLock

// runStandaloneHelper stands in for the kaji CLI: the daemon and its terminal workers. Its file name carries its version.
func runStandaloneHelper(args []string) int {
	// Not os.Args[0], which stays when a daemon continues in another build.
	var (
		exe string
		err error
	)
	if script := os.Getenv(swapHelperScriptEnv); script != "" {
		exe = script
		daemonExecutable = func() (string, error) { return script, nil }
		server.ExecutableSHA256 = sync.OnceValues(func() (string, error) {
			return devrelease.Digest(script)
		})
	} else {
		exe, err = os.Executable()
		if err != nil {
			return 1
		}
	}
	server.Version = strings.TrimPrefix(filepath.Base(exe), "kaji-")
	if server.Version == "broken" {
		return 3
	}
	var listen string
	var serviceManaged bool
	run := &cobra.Command{Use: "run", RunE: func(*cobra.Command, []string) error {
		if server.Version == "0.9.0.0" && os.Getenv("KAJI_DAEMON_HANDOVER") != "" {
			// It passes the rehearsal and crashes as soon as it took over.
			_ = syscall.Kill(os.Getpid(), syscall.SIGKILL)
		}
		if server.Version == "0.8.5.0" {
			// It passes the rehearsal and hangs while it starts.
			takeoverStartTimeout = time.Second
			startServer = func(server.Options) (*server.Daemon, error) { select {} }
		}
		if server.Version == "0.5.0.0" {
			// Only an official release has an updater.
			server.Channel = server.ChannelRelease
		}
		if server.Version == "0.6.0.0" {
			trialLife = 100 * time.Millisecond
		}
		if server.Version == "0.6.5.0" {
			// It is told to stop while it reads its own build, which is after the daemon started.
			build := filepath.Join(cmdutil.FlagHome, "build")
			if err := syscall.Mkfifo(build, 0o600); err != nil {
				return err
			}
			daemonExecutable = func() (string, error) { return build, nil }
			go func() {
				f, err := os.OpenFile(build, os.O_WRONLY, 0)
				if err != nil {
					return
				}
				_ = syscall.Kill(os.Getpid(), syscall.SIGTERM)
				time.Sleep(200 * time.Millisecond)
				_ = f.Close()
			}()
		}
		if server.Version == "0.6.6.0" {
			// It is told to stop while it starts, as soon as it has its port.
			startServer = func(opts server.Options) (*server.Daemon, error) {
				listening := opts.OnListening
				opts.OnListening = func() {
					listening()
					_ = syscall.Kill(os.Getpid(), syscall.SIGTERM)
					time.Sleep(200 * time.Millisecond)
				}
				return server.Start(opts)
			}
		}
		if server.Version == "0.8.0.0" {
			// It passes the rehearsal and cannot start.
			mgr, err := config.Open(cmdutil.FlagHome)
			if err != nil {
				return err
			}
			if heldLock, err = mgr.AcquireLock(); err != nil {
				return err
			}
		}
		return RunDaemon(listen, serviceManaged, WebUI{})
	}}
	run.Flags().StringVar(&listen, "listen", "", "")
	run.Flags().BoolVar(&serviceManaged, "service-managed", false, "")
	daemon := &cobra.Command{Use: "daemon"}
	daemon.PersistentFlags().StringVar(&cmdutil.FlagHome, "home", "", "")
	daemon.AddCommand(run, NewDaemonRehearseCmd())
	root := &cobra.Command{Use: "kaji", SilenceUsage: true}
	root.AddCommand(daemon, toolcmd.NewPTYWorkerCmd())
	root.SetArgs(args)
	if err := root.Execute(); err != nil {
		return 1
	}
	return 0
}

func connectTo(t *testing.T, ctx context.Context, home string) (*client.Client, control.Instance) {
	t.Helper()
	inst, ok, err := control.Find(home)
	if err != nil || !ok || !inst.Healthy {
		t.Fatalf("find the daemon: %+v, %v, %v", inst, ok, err)
	}
	cl, err := devrelease.Connect(ctx, home, inst)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cl.Close() })
	return cl, inst
}

// versionOf links binary under the name of a release, which has four numbers.
func versionOf(t *testing.T, binary, version string) devrelease.DaemonTarget {
	t.Helper()
	path := filepath.Join(filepath.Dir(binary), "kaji-"+version)
	if err := os.Link(binary, path); err != nil {
		t.Fatal(err)
	}
	sum, err := devrelease.Digest(path)
	if err != nil {
		t.Fatal(err)
	}
	return devrelease.DaemonTarget{Binary: path, SHA256: sum, Version: version}
}

// standaloneTest is a home whose daemon runs a script and a terminal.
type standaloneTest struct {
	*testing.T
	ctx       context.Context
	home, cwd string
	cl        *client.Client
	inst      control.Instance
	ws        string
	script    protocol.ScriptStatus
	term      protocol.TerminalInfo
}

func startStandalone(t *testing.T, binary string) *standaloneTest {
	t.Helper()
	t.Setenv(standaloneHelperEnv, "1")
	home, err := os.MkdirTemp("/tmp", "kaji-home-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		// Asked to shut down, the daemon ends its terminals. A signal leaves them to the next daemon, and none comes for this home.
		if err := devrelease.Shutdown(home, false); err != nil {
			t.Errorf("shut down the daemon: %v", err)
			_, _ = control.Stop(home, control.StopOptions{Timeout: 20 * time.Second, Force: true})
		}
		// A worker removes its socket as it ends.
		workers := filepath.Join(home, "terminals", "*.sock")
		left, _ := filepath.Glob(workers)
		for deadline := time.Now().Add(5 * time.Second); len(left) > 0 && time.Now().Before(deadline); left, _ = filepath.Glob(workers) {
			time.Sleep(20 * time.Millisecond)
		}
		if len(left) > 0 {
			t.Errorf("terminals outlive the test: %v", left)
		}
		// A worker ends with its shell. After a failed test it would otherwise run on this computer for good.
		for _, socket := range left {
			var worker struct {
				ShellPID int `json:"shellPid"`
			}
			data, err := os.ReadFile(strings.TrimSuffix(socket, ".sock") + ".json")
			if err == nil && json.Unmarshal(data, &worker) == nil && worker.ShellPID > 0 {
				_ = syscall.Kill(worker.ShellPID, syscall.SIGKILL)
			}
		}
		_ = os.RemoveAll(home)
	})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	if _, err := control.Start(control.StartOptions{Home: home, Binary: binary, Args: []string{"--listen", "127.0.0.1:0"}, Timeout: time.Minute}); err != nil {
		t.Fatal(err)
	}
	s := &standaloneTest{T: t, ctx: ctx, home: home, cwd: t.TempDir()}
	s.cl, s.inst = connectTo(t, ctx, home)
	if err := os.WriteFile(filepath.Join(s.cwd, "kaji.yaml"), []byte("scripts:\n  - id: dev\n    command: \"i=0; while :; do i=$((i+1)); echo line $i; sleep 0.05; done\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ws, err := s.cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: s.cwd})
	if err != nil {
		t.Fatal(err)
	}
	s.ws = ws.Workspace.ID
	if s.script, err = s.cl.StartScript(ctx, s.ws, s.cwd, "dev"); err != nil {
		t.Fatal(err)
	}
	if s.term, err = s.cl.CreateTerminal(ctx, protocol.CreateTerminalRequest{WorkspaceID: s.ws, Cwd: s.cwd}); err != nil {
		t.Fatal(err)
	}
	return s
}

// roll asks for action, for protocol.DaemonDeploy with target, and returns its outcome.
func (s *standaloneTest) roll(action string, target devrelease.DaemonTarget) protocol.DaemonRollout {
	s.Helper()
	before, err := s.cl.DaemonVersions(s.ctx)
	if err != nil {
		s.Fatal(err)
	}
	if action == protocol.DaemonDeploy {
		if err := selfupdate.Offer(s.home, target); err != nil {
			s.Fatal(err)
		}
	}
	if err := s.cl.DaemonVersionAction(s.ctx, action); err != nil {
		s.Fatal(err)
	}
	for {
		if inst, ok, err := control.Find(s.home); err == nil && ok && inst.Healthy {
			if cl, err := devrelease.Connect(s.ctx, s.home, inst); err == nil {
				st, err := cl.DaemonVersions(s.ctx)
				_ = cl.Close()
				if r := st.Rollout; err == nil && r != nil && r.State != protocol.RolloutRunning && (before.Rollout == nil || !r.StartedAt.Equal(before.Rollout.StartedAt)) {
					s.cl, s.inst = connectTo(s.T, s.ctx, s.home)
					return *r
				}
			}
		}
		select {
		case <-s.ctx.Done():
			log, _ := os.ReadFile(filepath.Join(s.home, "daemon.log"))
			s.Fatalf("no outcome of %s %s\n%s", action, target.Version, log)
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// goesOn checks that version runs, and that the script and the terminal are the ones from the start.
func (s *standaloneTest) goesOn(version string) {
	s.Helper()
	if s.inst.Version != version {
		s.Fatalf("%s runs, want %s", s.inst.Version, version)
	}
	written := func() string {
		s.Helper()
		list, _, err := s.cl.ListScripts(s.ctx, s.ws, s.cwd)
		if err != nil || len(list) != 1 || !list[0].Running || list[0].PID != s.script.PID {
			s.Fatalf("scripts of %s: %+v, %v, want PID %d", version, list, err, s.script.PID)
		}
		return list[0].OutputTail
	}
	first := written()
	tail := written()
	// A busy computer can keep the script from its next line for a while.
	for deadline := time.Now().Add(10 * time.Second); tail == first; tail = written() {
		if time.Now().After(deadline) {
			s.Fatalf("the script writes no more: %q", tail)
		}
		time.Sleep(20 * time.Millisecond)
	}
	// Every line arrived, also those written while no daemon read.
	last := 0
	for _, line := range strings.Split(strings.TrimSpace(tail), "\n")[1:] {
		var n int
		if _, err := fmt.Sscanf(line, "line %d", &n); err != nil || last != 0 && n != last+1 {
			break
		}
		last = n
	}
	if !strings.HasSuffix(strings.TrimSpace(tail), fmt.Sprintf("line %d", last)) {
		s.Fatalf("lines are missing after %d: %q", last, tail)
	}
	terms, err := s.cl.ListTerminals(s.ctx, s.ws)
	if err != nil || len(terms) != 1 || terms[0].ID != s.term.ID || !terms[0].Active {
		s.Fatalf("terminals of %s: %+v, %v", version, terms, err)
	}
}

func TestADaemonReplacesItselfBesideRunningWork(t *testing.T) {
	first, other, _ := makeSwapTestBinaries(t)
	v1, v2 := versionOf(t, first, "0.1.0.0"), versionOf(t, other, "0.2.0.0")
	s := startStandalone(t, v1.Binary)
	started := s.inst

	// The demo provider's turn runs in the daemon itself, so nothing may take over from it.
	a, err := s.cl.CreateSession(s.ctx, protocol.CreateSessionRequest{Cwd: s.cwd, Config: protocol.SessionConfig{Provider: "demo"}, Prompt: "Run shell verification with permission"})
	if err != nil {
		t.Fatal(err)
	}
	for b, err := s.cl.DaemonBusy(s.ctx); err != nil || !b.Busy; b, err = s.cl.DaemonBusy(s.ctx) {
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if r := s.roll(protocol.DaemonDeploy, v2); r.State != protocol.RolloutWaiting || !strings.HasPrefix(r.Error, "busy: ") {
		t.Fatalf("replace a busy daemon: %+v", r)
	}
	if b, err := s.cl.DaemonBusy(s.ctx); err != nil || b.PreparingRestart {
		t.Fatalf("the busy daemon does not go on: %+v, %v", b, err)
	}
	if err := s.cl.DeleteSession(s.ctx, a.ID); err != nil {
		t.Fatal(err)
	}

	// Whoever looks for the daemon meanwhile finds it, and nobody's connection is refused.
	replaced, missed := make(chan struct{}), make(chan error, 2)
	watch := func(look func() error) {
		for {
			if err := look(); err != nil {
				missed <- err
				return
			}
			select {
			case <-replaced:
				missed <- nil
				return
			case <-time.After(5 * time.Millisecond):
			}
		}
	}
	go watch(func() error {
		if inst, ok, err := control.Find(s.home); err != nil || !ok || !inst.Healthy {
			return fmt.Errorf("found %+v, %v, %v", inst, ok, err)
		}
		return nil
	})
	go watch(func() error {
		c, err := net.Dial("tcp", started.ListenAddr)
		if err != nil {
			return err
		}
		defer c.Close()
		// It waits until a daemon took the connection, whatever comes of it. While one hands over to the next nobody does, and the system holds only 128 for them.
		_ = c.SetDeadline(time.Now().Add(30 * time.Second))
		_, _ = io.WriteString(c, "GET /health HTTP/1.0\r\n\r\n")
		_, _ = c.Read(make([]byte, 1))
		return nil
	})
	if r := s.roll(protocol.DaemonDeploy, v2); r.State != protocol.RolloutDone || r.From != "0.1.0.0" || r.To != "0.2.0.0" {
		t.Fatalf("rollout %+v", r)
	}
	close(replaced)
	for range 2 {
		if err := <-missed; err != nil {
			t.Fatal(err)
		}
	}
	s.goesOn("0.2.0.0")
	if s.inst.PID != started.PID || s.inst.ListenAddr != started.ListenAddr {
		t.Fatalf("after the takeover: %+v, before: %+v", s.inst, started)
	}
	if v, bin, ok := devrelease.SelectedDaemon(s.home); !ok || v != "0.2.0.0" || bin != v2.Binary {
		t.Fatalf("selected %s %s %v", v, bin, ok)
	}
	if err := s.cl.DaemonVersionAction(s.ctx, protocol.DaemonUpdate); err == nil || !strings.Contains(err.Error(), "official releases") {
		t.Fatalf("update a build that is not a release: %v", err)
	}

	// A rollback brings the previous version in the same way, and auto-update skips the one it replaced.
	if r := s.roll(protocol.DaemonRollBack, v1); r.State != protocol.RolloutDone || r.To != "0.1.0.0" {
		t.Fatalf("rollback %+v", r)
	}
	s.goesOn("0.1.0.0")
	if data, err := os.ReadFile(filepath.Join(s.home, "auto-update.json")); err != nil || !strings.Contains(string(data), "0.2.0.0") {
		t.Fatalf("skipped release: %s, %v", data, err)
	}
	if st, err := s.cl.DaemonVersions(s.ctx); err != nil || st.Previous != "" {
		t.Fatalf("a rollback can be rolled back: %+v, %v", st, err)
	}

	// The script ends as a child of the process that started it several versions ago.
	if err := s.cl.StopScript(s.ctx, s.ws, "", "dev"); err != nil {
		t.Fatal(err)
	}
	if err := devrelease.Shutdown(s.home, false); err != nil {
		t.Fatal(err)
	}
	if inst, ok, err := control.Find(s.home); ok || err != nil {
		t.Fatalf("found %+v after the daemon stopped, %v", inst, err)
	}
	// The system gives the address back a fraction of a millisecond after the process counts as gone. Whoever holds it longer is a process that was left behind.
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		ln, err := net.Listen("tcp", started.ListenAddr)
		if err == nil {
			_ = ln.Close()
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the address is still taken after the daemon stopped: %v", err)
		}
	}
}

// One that whoever started it left behind updated itself for hours and collected the caches that builds were using.
func TestATrialKeepsToItself(t *testing.T) {
	first, other, _ := makeSwapTestBinaries(t)
	t.Setenv(devrelease.TrialEnv, "1")
	s := startStandalone(t, versionOf(t, first, "0.5.0.0").Binary)
	if v, err := s.cl.DaemonVersions(s.ctx); err != nil || v.Update != nil {
		t.Errorf("a trial looks for updates: %+v, %v", v, err)
	}

	home := t.TempDir()
	// It may be over before anybody sees it ready, which is an error here too.
	res, _ := control.Start(control.StartOptions{Home: home, Binary: versionOf(t, other, "0.6.0.0").Binary, Args: []string{"--listen", "127.0.0.1:0"}, Timeout: time.Minute})
	for control.Alive(home) {
		if s.ctx.Err() != nil {
			t.Fatalf("the trial goes on: %+v", res)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if log, _ := os.ReadFile(filepath.Join(home, "daemon.log")); !strings.Contains(string(log), "nobody ended this trial") {
		t.Errorf("the trial did not end by itself: %s", log)
	}
}

// The signal ended the process at once, so a mirror that was being written was taken for one that the user had edited.
func TestASignalClosesADaemonThatJustStarted(t *testing.T) {
	first, _, _ := makeSwapTestBinaries(t)
	t.Setenv(standaloneHelperEnv, "1")
	for version, when := range map[string]string{"0.6.5.0": "after its start", "0.6.6.0": "during its start"} {
		t.Run(when, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			out, err := exec.CommandContext(ctx, versionOf(t, first, version).Binary, "daemon", "run", "--home", t.TempDir(), "--listen", "127.0.0.1:0").CombinedOutput()
			if err != nil || !strings.Contains(string(out), "Shutting down Kaji daemon") {
				t.Fatalf("the daemon did not close: %v\n%s", err, out)
			}
		})
	}
}

func TestABuildThatDoesNotWorkIsReplacedByThePreviousOne(t *testing.T) {
	first, other, broken := makeSwapTestBinaries(t)
	s := startStandalone(t, versionOf(t, first, "0.1.0.0").Binary)

	// One that fails the rehearsal changes nothing.
	sum, err := devrelease.Digest(broken)
	if err != nil {
		t.Fatal(err)
	}
	if r := s.roll(protocol.DaemonDeploy, devrelease.DaemonTarget{Binary: broken, SHA256: sum, Version: "0.7.0.0"}); r.State != protocol.RolloutFailed || !strings.Contains(r.Error, "not ready") {
		t.Fatalf("a broken build: %+v", r)
	}
	s.goesOn("0.1.0.0")

	// One that cannot start brings the previous one back by itself, with the script and the terminal.
	if r := s.roll(protocol.DaemonDeploy, versionOf(t, other, "0.8.0.0")); r.State != protocol.RolloutFailed || r.To != "0.8.0.0" {
		t.Fatalf("a build that cannot start: %+v", r)
	}
	s.goesOn("0.1.0.0")
	if _, _, ok := devrelease.SelectedDaemon(s.home); ok {
		t.Fatal("the build that cannot start is still selected")
	}

	// So does one that hangs.
	if r := s.roll(protocol.DaemonDeploy, versionOf(t, other, "0.8.5.0")); r.State != protocol.RolloutFailed || !strings.Contains(r.Error, "did not start within") {
		t.Fatalf("a build that hangs: %+v", r)
	}
	s.goesOn("0.1.0.0")

	// One that crashes is gone when somebody, such as launchd, starts the daemon again. The terminal outlives the crash.
	crashing := versionOf(t, other, "0.9.0.0")
	if err := selfupdate.Offer(s.home, crashing); err != nil {
		t.Fatal(err)
	}
	if err := s.cl.DaemonVersionAction(s.ctx, protocol.DaemonDeploy); err != nil {
		t.Fatal(err)
	}
	for control.Alive(s.home) {
		if s.ctx.Err() != nil {
			t.Fatal("the build did not crash")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, err := control.Start(control.StartOptions{Home: s.home, Binary: crashing.Binary, Args: []string{"--listen", s.inst.ListenAddr}, Timeout: time.Minute}); err != nil {
		t.Fatal(err)
	}
	s.cl, s.inst = connectTo(t, s.ctx, s.home)
	st, err := s.cl.DaemonVersions(s.ctx)
	if err != nil || st.Version != "0.1.0.0" || st.Rollout == nil || st.Rollout.State != protocol.RolloutFailed || !strings.Contains(st.Rollout.Error, "0.9.0.0 ended unexpectedly") {
		t.Fatalf("after the crash: %+v %+v, %v", st, st.Rollout, err)
	}
	if terms, err := s.cl.ListTerminals(s.ctx, s.ws); err != nil || len(terms) != 1 || terms[0].ID != s.term.ID || !terms[0].Active {
		t.Fatalf("terminals after the crash: %+v, %v", terms, err)
	}
}
