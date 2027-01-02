//go:build !js

package daemoncmd

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/release/backendrelease"
	"github.com/yldm-ai/kaji/packages/daemon/release/devrelease"
	"github.com/yldm-ai/kaji/packages/daemon/release/rollout"
	"github.com/yldm-ai/kaji/packages/daemon/release/rolloutlog"
	"github.com/yldm-ai/kaji/packages/daemon/release/selfupdate"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/daemon/system/control"
	"github.com/yldm-ai/kaji/packages/daemon/system/service"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
)

// daemonExecutable returns the path to the running daemon executable; overridden in tests that invoke the test binary through a lightweight wrapper script.
var daemonExecutable = os.Executable

// RunDaemon runs a standalone daemon, which replaces itself by other versions, until SIGINT/SIGTERM or a shutdown RPC.
func RunDaemon(listen string, serviceManaged bool, web WebUI) error {
	inherited, replaced, err := selfupdate.Inherit()
	if err != nil {
		slog.Warn("take over from the previous daemon", "err", err)
	}
	prepareDaemonEnv()
	exe, err := daemonExecutable()
	if err != nil {
		return err
	}
	mgr, err := config.Open(cmdutil.FlagHome)
	if err != nil {
		if replaced && inherited.Listener != nil {
			if home, herr := config.ResolveHomeDir(cmdutil.FlagHome); herr == nil {
				return selfupdate.GoBack(home, inherited, err)
			}
		}
		return err
	}
	home := mgr.HomeDir()
	if !replaced {
		if rec, ok := config.RunningDaemon(home); ok {
			return &config.DaemonRunningError{HomeDir: home, Record: &rec}
		}
		if err := startOther(home, exe, serviceManaged); err != nil {
			return err
		}
		if inherited, err = listenOn(listen, mgr.Config().ListenAddr); err != nil {
			return err
		}
	}
	r := &standalone{home: home, exe: exe, serviceManaged: serviceManaged, web: web, inherited: inherited,
		intents: make(chan server.LifecycleIntent, 1), closed: make(chan error, 1), ready: make(chan struct{})}
	started := func() {}
	if replaced {
		started = goBackAfter(takeoverStartTimeout, home, inherited)
	}
	// From the moment the daemon has its port it does work that is to be closed in order, long before its start returns on a busy computer. A signal is kept until run waits for it. Before that it ends the process at once.
	sigs := make(chan os.Signal, 1)
	defer signal.Stop(sigs)
	d, err := r.start(func() { signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM) })
	started()
	if err == nil && replaced {
		if inst, ok, ferr := control.Find(home); ferr != nil || !ok || !inst.Answers(healthTimeout) {
			err = errors.Join(errors.New("the daemon started but does not answer"), ferr)
			d.Drain(0)
			inherited.Scripts = d.HandedScripts()
			d.Close()
		}
	}
	if err != nil {
		if replaced {
			return selfupdate.GoBack(home, inherited, err)
		}
		return err
	}
	if serviceManaged {
		if err := service.RaisePriority(home); err != nil {
			slog.Warn("give the installed service normal priority", "err", err)
		}
	}
	if os.Getenv(devrelease.TrialEnv) != "1" {
		// A busy systemd takes seconds to answer, and the daemon is to hear of a signal meanwhile.
		go func() {
			if err := service.KeepOnline(home); err != nil {
				slog.Warn("keep memory for the daemon", "err", err)
			}
		}()
	}
	return r.run(d, sigs)
}

// healthTimeout is how long a daemon that took over has to answer the first request.
const healthTimeout = 10 * time.Second

// trialLife is how long a trial (see devrelease.TrialEnv) runs when whoever started it is gone.
var trialLife = 10 * time.Minute

// takeoverStartTimeout is how long a daemon that took over has to start. Its rehearsal already did the same work with a copy of the database.
var takeoverStartTimeout = 3 * time.Minute

// startServer is replaced in tests.
var startServer = server.Start

// goBackAfter goes back to the build before this one when the returned function is not called within d.
func goBackAfter(d time.Duration, home string, h selfupdate.Handover) func() {
	t := time.AfterFunc(d, func() {
		err := selfupdate.GoBack(home, h, fmt.Errorf("the daemon did not start within %s", d))
		slog.Error("go back to the previous daemon", "err", err)
		os.Exit(1)
	})
	return func() {
		if !t.Stop() {
			// The other build replaces this process at any moment.
			select {}
		}
	}
}

// startOther continues in another build when this one is not what the home is to run: the build before one that crashed on trial, or, for a service, whose definition names the binary it was installed with, the update installed since.
func startOther(home, exe string, serviceManaged bool) error {
	rec := selfupdate.LoadRecord(home)
	previous, err := rec.Crashed(home)
	if err != nil {
		slog.Warn("record the daemon that crashed", "err", err)
	}
	if previous != "" && previous != exe {
		fmt.Printf("Going back to %s: %s\n", previous, rec.Rollout.Error)
		return reexecDaemon(previous)
	}
	if !serviceManaged {
		return nil
	}
	if newer := newerRelease(home); newer != "" {
		fmt.Printf("Starting the installed update %s\n", newer)
		if err := reexecDaemon(newer); err != nil {
			slog.Warn("start the installed update", "binary", newer, "err", err)
		}
	}
	return nil
}

// listenOn opens the public address of a daemon that starts anew.
func listenOn(addr, configured string) (h selfupdate.Handover, err error) {
	ln, err := net.Listen("tcp", cmp.Or(addr, configured))
	if err != nil {
		return h, fmt.Errorf("listen %s: %w", cmp.Or(addr, configured), err)
	}
	defer ln.Close()
	h.Addr = ln.Addr().String()
	h.Listener, err = ln.(*net.TCPListener).File()
	return h, err
}

// standalone is the daemon in this process with what replaces it.
type standalone struct {
	home, exe      string
	serviceManaged bool
	web            WebUI
	inherited      selfupdate.Handover
	intents        chan server.LifecycleIntent
	// closed delivers why the process ends after its daemon closed for a replacement that did not come.
	closed chan error
	// ready is closed once replacer and updater are set. The daemon may answer clients before.
	ready    chan struct{}
	replacer *selfupdate.Replacer
	updater  *selfupdate.Updater
	stopWork context.CancelFunc
}

// start calls listening as soon as the daemon has its port.
func (r *standalone) start(listening func()) (*server.Daemon, error) {
	// The daemon closes its listener. The file keeps the address open.
	ln, err := net.FileListener(r.inherited.Listener)
	if err != nil {
		return nil, err
	}
	d, err := startServer(server.Options{
		HomeDir:        r.home,
		ServiceManaged: r.serviceManaged,
		WorkerBinary:   r.exe,
		WebUIHandler:   r.web.Handler,
		WebUIDir:       r.web.Dir,
		WebUI:          r.web.Fetch,
		Listener:       ln,
		OnListening:    listening,
		Scripts:        r.inherited.Scripts,
		Versions:       r.versions,
		VersionAction:  r.act,
		OnLifecycle: func(in server.LifecycleIntent) {
			select {
			case r.intents <- in:
			default:
			}
		},
	})
	if err != nil {
		_ = ln.Close()
	}
	return d, err
}

// run serves until the daemon is to end, as by one of sigs. work, which offers replacements and collects garbage, ends as soon as the daemon starts to hand over.
func (r *standalone) run(d *server.Daemon, sigs <-chan os.Signal) error {
	work, stopWork := context.WithCancel(context.Background())
	defer stopWork()
	self, err := devrelease.Digest(r.exe)
	if err != nil {
		slog.Warn("read the daemon's own build", "err", err)
	}
	r.replacer = &selfupdate.Replacer{
		Home:     r.home,
		Target:   devrelease.DaemonTarget{Binary: r.exe, SHA256: self, Version: server.Version},
		Daemon:   drainingDaemon{d, stopWork},
		Listener: r.inherited.Listener,
		Addr:     r.inherited.Addr,
		Select:   func(from, to devrelease.DaemonTarget) error { return selectVersion(r.home, from, to) },
		Closed:   func(err error) { r.closed <- err },
		Newer:    backendrelease.Newer,
	}
	if err := r.replacer.Begin(work); err != nil {
		slog.Warn("record the version that runs", "err", err)
	}
	trial := os.Getenv(devrelease.TrialEnv) == "1"
	var trialOver <-chan time.Time
	if trial {
		trialOver = time.After(trialLife)
	}
	if server.BuildChannel() == server.ChannelRelease && !trial {
		r.updater = newUpdater(r.home, r.replacer, d.AutoUpdateChanged)
		go r.updater.Run(work)
	}
	close(r.ready)
	fmt.Printf("Kaji daemon v%s listening on %s (serverId=%s)\n", server.Version, d.WSURL(), d.ServerID())
	if r.web.Handler != nil {
		fmt.Printf("Web UI: http://%s/\n", d.Addr())
	}
	followDaemon(r.home, r.exe, r.serviceManaged)
	if !trial {
		d.StartGC(work)
	}

	settle := func() {
		if err := r.replacer.Settle(); err != nil {
			slog.Warn("record that the daemon ended on request", "err", err)
		}
	}
	select {
	case <-sigs:
		fmt.Println("\nShutting down Kaji daemon...")
		stopWork()
		settle()
		d.Close()
		return nil
	case <-trialOver:
		slog.Warn("nobody ended this trial")
		stopWork()
		d.Close()
		return nil
	case err := <-r.closed:
		return err
	case in := <-r.intents:
		// The daemon closed itself before delivering the intent.
		stopWork()
		settle()
		if in.Action == server.LifecycleRestart {
			fmt.Printf("Restarting Kaji daemon (%s)...\n", in.Reason)
			return reexecDaemon(r.exe)
		}
		fmt.Println("Kaji daemon shut down by request.")
		return nil
	}
}

func (r *standalone) versions() protocol.DaemonVersions {
	st := protocol.DaemonVersions{Version: server.Version}
	select {
	case <-r.ready:
	default:
		// The replacer does not have the record yet.
		st.Rollout = selfupdate.LoadRecord(r.home).Rollout
		return st
	}
	st.Rollout = r.replacer.Rollout()
	if r.updater != nil {
		up := r.updater.Status()
		st.Update = &up
	}
	prev, _ := previousDaemon(r.home, server.Version)
	st.Previous = prev.Version
	return st
}

// act starts an action that a client asked for.
func (r *standalone) act(req protocol.DaemonVersionAction) error {
	<-r.ready
	switch req.Action {
	case protocol.DaemonUpdate:
		if r.updater == nil {
			return errors.New("only official releases update themselves; use `kaji daemon swap` for a build of your own")
		}
		return r.updater.Check()
	case protocol.DaemonRollBack:
		target, undo, err := rollBackTarget(r.home, server.Version)
		if err != nil {
			return err
		}
		return r.replacer.Start(req.Action, target, undo)
	case protocol.DaemonDeploy:
		target, err := selfupdate.Offered(r.home)
		if err != nil {
			return err
		}
		return r.replacer.Start(req.Action, target, func() {})
	}
	return fmt.Errorf("unknown action %q", req.Action)
}

// selectVersion stores that home runs to from now on.
func selectVersion(home string, from, to devrelease.DaemonTarget) error {
	before, err := devrelease.LoadDaemonSelection(home)
	if err != nil {
		return err
	}
	after, err := devrelease.SelectDaemon(home, to)
	if err == nil && before.Current.ID == "" && before.Current.Binary != from.Binary {
		// The daemon was installed by hand, so nothing selected it. It is still the one to roll back to.
		if after.Previous = from; server.BuildChannel() == server.ChannelRelease {
			after.Previous.Repo = backendrelease.Repository
		}
		err = devrelease.SaveDaemonSelection(home, after)
	}
	return err
}

// drainingDaemon stops the updater and the garbage collection when the daemon hands over.
type drainingDaemon struct {
	*server.Daemon
	stopWork func()
}

func (d drainingDaemon) Drain(wait time.Duration) protocol.DaemonPrepareRestartResponse {
	resp := d.Daemon.Drain(wait)
	if resp.Ready {
		d.stopWork()
	}
	return resp
}

// NewDaemonRehearseCmd returns the command with which a running daemon asks another build whether it could take over (see selfupdate.Replacer).
func NewDaemonRehearseCmd() *cobra.Command {
	return &cobra.Command{Use: "rehearse", Hidden: true, Args: cobra.NoArgs, RunE: func(*cobra.Command, []string) error {
		home, err := config.ResolveHomeDir(cmdutil.FlagHome)
		if err != nil {
			return err
		}
		if err := rehearse(home); err != nil {
			return err
		}
		fmt.Println(server.Version)
		return nil
	}}
}

// newerRelease returns the binary that auto-update or a rollout installed for home, when this one is an older release.
func newerRelease(home string) string {
	if _, ok := newerSelection(home); !ok {
		return ""
	}
	return devrelease.ActiveDaemonBinary(home)
}

// newerSelection returns the build selected for home when this binary is a release and an update or `kaji rollout` selected something newer.
func newerSelection(home string) (devrelease.DaemonTarget, bool) {
	if server.BuildChannel() != server.ChannelRelease {
		return devrelease.DaemonTarget{}, false
	}
	sel, err := devrelease.LoadDaemonSelection(home)
	if err != nil {
		return devrelease.DaemonTarget{}, false
	}
	next := sel.Current
	switch next.Repo {
	case backendrelease.Repository:
		return next, backendrelease.Newer(next.Version, server.Version)
	case rollout.Repo:
		return next, next.Version != server.Version && !backendrelease.Downgrade(server.Version, next.Version)
	}
	return devrelease.DaemonTarget{}, false
}

// previousDaemon returns the version before active, when it is older and still selected as such.
func previousDaemon(home, active string) (devrelease.DaemonTarget, bool) {
	sel, err := devrelease.LoadDaemonSelection(home)
	if err != nil || !backendrelease.Newer(active, sel.Previous.Version) {
		return devrelease.DaemonTarget{}, false
	}
	return sel.Previous, true
}

// rollBackTarget returns the version before active, checked and ready to run, and makes auto-update skip active until undo.
func rollBackTarget(home, active string) (target devrelease.DaemonTarget, undo func(), err error) {
	prev, ok := previousDaemon(home, active)
	if !ok {
		return target, nil, errors.New("there is no previous version to roll back to")
	}
	bin, _, err := devrelease.VerifyDaemonTarget(home, prev)
	if err != nil {
		return target, nil, fmt.Errorf("the previous version %s cannot be used: %w", prev.Version, err)
	}
	prev.ID, prev.Binary = "", bin
	undo, err = selfupdate.Skip(home, active, "it was rolled back")
	return prev, undo, err
}

// rehearse checks that this version can work with the config and the database of home, while another daemon uses them.
func rehearse(home string) error {
	if _, err := config.Open(home); err != nil {
		return err
	}
	return store.Rehearse(home)
}

func newUpdater(home string, replacer *selfupdate.Replacer, changed func(protocol.AutoUpdateStatus)) *selfupdate.Updater {
	return selfupdate.NewUpdater(&selfupdate.Updater{
		Home:    home,
		Version: server.Version,
		Config: func() protocol.AutoUpdateConfig {
			mgr, err := config.Open(home)
			if err != nil {
				// An unreadable config must not turn on what it may turn off.
				return protocol.AutoUpdateConfig{}
			}
			return mgr.Config().AutoUpdate
		},
		Latest: backendrelease.Latest,
		Fetch: func(ctx context.Context, version string) (devrelease.DaemonTarget, error) {
			return fetchRelease(ctx, home, version)
		},
		// Not the updater's context, which ends when this daemon hands over.
		Replace: func(_ context.Context, target devrelease.DaemonTarget) error {
			return replacer.Replace(context.Background(), protocol.DaemonUpdate, target)
		},
		Failed: func(version, reason string, rolledBack bool) {
			name, _ := os.Hostname()
			host := protocol.RolloutHost{Name: name, State: protocol.RolloutHostFailed, Version: server.Version, RolledBack: rolledBack}
			if err := rolloutlog.Append(home, protocol.HookRolloutHostFailed, protocol.HookRollout{Repository: backendrelease.Repository, Version: version, Host: &host, Error: reason}); err != nil {
				slog.Warn("record the failed update", "err", err)
			}
		},
		Changed: changed,
		Log:     slog.Default(),
	})
}

func compatible(a, b protocol.ProtocolRange) bool {
	_, ok := a.Common(b)
	return ok
}

// fetchRelease downloads the signed CLI of a release and runs it in an empty home of its own to see that it works on this machine.
func fetchRelease(ctx context.Context, home, version string) (devrelease.DaemonTarget, error) {
	var zero devrelease.DaemonTarget
	fetch := backendrelease.ForHost(home, version)
	if fetch == nil {
		return zero, fmt.Errorf("%s is not a release", version)
	}
	bin, err := fetch(ctx, sshtunnel.Platform{OS: runtime.GOOS, Arch: runtime.GOARCH})
	if err != nil {
		return zero, err
	}
	if err := os.Chmod(bin.Path, 0o700); err != nil {
		return zero, err
	}
	info, err := devrelease.ProbeBinary(ctx, bin.Path)
	if err != nil {
		return zero, fmt.Errorf("try out %s: %w", filepath.Base(bin.Path), err)
	}
	if info.Version != version {
		return zero, fmt.Errorf("the download is version %s, not %s", info.Version, version)
	}
	if ours, theirs := protocol.SupportedProtocols(), protocol.AnnouncedProtocols(info.MinProtocolVersion, info.ProtocolVersion); !compatible(ours, theirs) {
		return zero, fmt.Errorf("%s speaks protocol version %s and this daemon %s, so apps and tools that work now could no longer connect: it is not installed by itself, install it by hand together with them", version, theirs, ours)
	}
	return devrelease.DaemonTarget{Binary: bin.Path, SHA256: bin.SHA256, Version: version, Repo: backendrelease.Repository, Protocol: info.ProtocolVersion, MinProtocol: info.MinProtocolVersion}, nil
}
