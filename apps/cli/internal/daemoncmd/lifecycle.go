//go:build !js

package daemoncmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"reflect"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	jsonv2 "github.com/go-json-experiment/json"
	jsonv1 "github.com/go-json-experiment/json/v1"
	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/release/devrelease"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/daemon/system/control"
	"github.com/yldm-ai/kaji/packages/daemon/system/service"
	"github.com/yldm-ai/kaji/packages/protocol"
	"go.yaml.in/yaml/v3"
)

// WebUI is how `kaji daemon run` was told to serve the web app; the zero value leaves it to web_ui.enabled.
type WebUI struct {
	// Handler serves the build in the folder Dir, or the one in this binary when Dir is empty.
	Handler http.Handler
	Dir     string
	// Fetch has the daemon get the web app of its release, for a binary without one.
	Fetch bool
}

// RunDaemonForeground runs a daemon that listens itself until SIGINT/SIGTERM or a shutdown RPC, and replaces the process on a restart RPC. The desktop app's daemon runs like this, because the app replaces it, and so does every daemon on Windows; see RunDaemon for the others.
func RunDaemonForeground(listen string, desktopManaged, serviceManaged bool, web WebUI, practice bool) error {
	prepareDaemonEnv()
	intents := make(chan server.LifecycleIntent, 1)
	exe, _ := os.Executable()
	d, err := server.Start(server.Options{
		HomeDir:        cmdutil.FlagHome,
		ListenAddr:     listen,
		DesktopManaged: desktopManaged,
		ServiceManaged: serviceManaged,
		WorkerBinary:   exe,
		WebUIHandler:   web.Handler,
		WebUIDir:       web.Dir,
		WebUI:          web.Fetch,
		StudioPractice: practice,
		OnLifecycle: func(in server.LifecycleIntent) {
			select {
			case intents <- in:
			default:
			}
		},
	})
	if err != nil {
		return err
	}
	fmt.Printf("Kaji daemon v%s listening on %s (serverId=%s)\n", server.Version, d.WSURL(), d.ServerID())
	if web.Handler != nil {
		fmt.Printf("Web UI: http://%s/\n", d.Addr())
	}
	d.StartGC(context.Background())
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(sigCh)
	select {
	case <-sigCh:
		fmt.Println("\nShutting down Kaji daemon...")
		d.Close()
		return nil
	case in := <-intents:
		// The daemon already closed itself before delivering the intent.
		if in.Action == server.LifecycleRestart {
			fmt.Printf("Restarting Kaji daemon (%s)...\n", in.Reason)
			return reexecDaemon(exe)
		}
		fmt.Println("Kaji daemon shut down by request.")
		return nil
	}
}

// NewDaemonLifecycleCmds returns the commands that manage the daemon process. bundledCLI finds the CLI of the running desktop app that uses a home.
func NewDaemonLifecycleCmds(bundledCLI func(home string) (string, error)) []*cobra.Command {
	return append(newDaemonVersionCmds(),
		newDaemonStartCmd(),
		newDaemonStopCmd(),
		newDaemonRestartCmd(),
		newDaemonReloadCmd(),
		newDaemonSwapCmd(bundledCLI),
		NewDaemonRehearseCmd(),
		newDaemonUpgradeCmd(),
		newDaemonLogsCmd(),
		newDaemonDiagnosticsCmd(),
		newDaemonProxyTestCmd(),
		newDaemonPicturesCmd(),
		newDaemonConfigCmd(),
		newDaemonWebUICmd(),
		newDaemonPhoneUICmd(),
		newDaemonAwakeCmd(), newDaemonComputerAppsCmd(),
		newDaemonBusyCmd(),
		newDaemonServiceCmd(),
		newDaemonLinkCLICmd(),
		newDaemonBackupCmd(),
		newDaemonExportCmd(), newDaemonImportCmd(),
		newDaemonStorageCmd(),
	)
}

// NewRootDaemonAliases mirrors Paseo's root shortcuts (start, status, restart, reload, pair) for the daemon commands.
func NewRootDaemonAliases() []*cobra.Command {
	start := newDaemonStartCmd()
	status := NewDaemonStatusCmd()
	restart := newDaemonRestartCmd()
	reload := newDaemonReloadCmd()
	pair := NewDaemonPairCmd()
	for _, c := range []*cobra.Command{start, status, restart, reload, pair} {
		c.Short += " (alias of `kaji daemon " + c.Name() + "`)"
	}
	return []*cobra.Command{start, status, restart, reload, pair}
}

func newDaemonStartCmd() *cobra.Command {
	var listen string
	var timeoutSec int
	cmd := &cobra.Command{
		Use:   "start",
		Short: "Start the local daemon in the background",
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := refuseRemoteHost("daemon start"); err != nil {
				return err
			}
			exe, err := os.Executable()
			if err != nil {
				return err
			}
			var extra []string
			if listen != "" {
				extra = append(extra, "--listen", listen)
			}
			timeout := time.Duration(timeoutSec) * time.Second
			moved := startInDesktopSession(exe, extra, timeout)
			res, err := control.Start(control.StartOptions{
				Home:    cmdutil.FlagHome,
				Binary:  exe,
				Args:    extra,
				Timeout: timeout,
			})
			if err != nil {
				return err
			}
			res.Spawned = res.Spawned || moved
			action := "already_running"
			if res.Spawned {
				action = "started"
			}
			cmdutil.PrintOutput(map[string]any{"action": action, "pid": res.Instance.PID, "listen": res.Instance.ListenAddr, "logPath": res.LogPath}, func() {
				verb := "Already running"
				if res.Spawned {
					verb = "Started"
				}
				fmt.Printf("%s: PID %d, listening on %s\nLogs: %s\n", verb, res.Instance.PID, res.Instance.ListenAddr, res.LogPath)
			})
			return nil
		},
	}
	cmd.Flags().StringVar(&listen, "listen", "", "Listen address (default from config.yaml, 127.0.0.1:6767)")
	cmd.Flags().IntVar(&timeoutSec, "timeout", int(control.DefaultStartTimeout/time.Second), "Readiness deadline in seconds")
	return cmd
}

// startInDesktopSession runs this very command in the desktop session of a Mac that it was called on over SSH, so the daemon's agents reach the login keychain. It is false when the daemon runs already or has to be started from here.
func startInDesktopSession(exe string, extra []string, timeout time.Duration) bool {
	if inst, ok, err := control.Find(cmdutil.FlagHome); err != nil || ok && inst.Healthy {
		return false
	}
	argv := []string{exe, "daemon", "start", "--timeout", strconv.Itoa(int(timeout / time.Second))}
	if cmdutil.FlagHome != "" {
		argv = append(argv, "--home", cmdutil.FlagHome)
	}
	return service.StartInDesktopSession(append(argv, extra...), timeout+5*time.Second)
}

// processStatus is what the status says of the daemon's process. Setup over SSH (sshtunnel) reads it and starts the next daemon with the same web app. A folder that holds no web build any more is left out, as it would keep that daemon from starting.
func processStatus(inst control.Instance, running bool) map[string]any {
	out := map[string]any{"running": running, "pid": inst.PID, "healthy": inst.Healthy, "desktopManaged": inst.DesktopManaged, "serviceManaged": inst.ServiceManaged}
	if web, err := inst.WebUIArgs(); err == nil && len(web) > 0 {
		out["webUI"], out["webUIDir"] = inst.WebUI, inst.WebUIDir
	}
	return out
}

func NewDaemonStatusCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show daemon process, endpoint and RPC status",
		RunE: func(cmd *cobra.Command, args []string) error {
			host, err := cmdutil.RemoteHost()
			if err != nil {
				return err
			}
			cli := cliBuild()
			out := map[string]any{"endpoint": cmdutil.ShownWSURL(), "cli": cli}
			var local control.Instance
			if host == "" {
				inst, running, err := control.Find(cmdutil.FlagHome)
				if err != nil {
					return err
				}
				local = inst
				out["process"] = processStatus(inst, running)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			var rpcErr error
			if cl, err := cmdutil.DialClient(ctx, client.EventHandlers{}); err != nil {
				rpcErr = err
			} else {
				defer cl.Close()
				st, err := cl.DaemonStatus(ctx)
				if err != nil {
					rpcErr = err
				} else {
					out["rpc"] = st
					if pages := cmdutil.ControlPages(ctx, cl); pages != nil {
						out["pages"] = pages
					}
					mismatch := cli.Differs(DaemonBuild(st))
					out["buildMismatch"] = mismatch
					// Another daemon may answer on the port of a home whose own does not run.
					if mismatch && st["serverId"] == local.ServerID {
						if binary := pinnedBinary(cmdutil.FlagHome, local); binary != "" {
							out["pinnedBinary"] = binary
						}
					}
				}
			}
			if rpcErr != nil {
				out["rpcError"] = rpcErr.Error()
			}
			cmdutil.PrintOutput(out, func() {
				st, online := out["rpc"].(map[string]any)
				fmt.Print(buildLines(cli, DaemonBuild(st), online, versionFix(cli, DaemonBuild(st), host, st["homeDir"])))
				endpointNote := ""
				if p, ok := out["process"].(map[string]any); ok {
					if p["running"] == true {
						kind := "standalone"
						if p["desktopManaged"] == true {
							kind = "managed by the desktop app"
						} else if p["serviceManaged"] == true {
							kind = "managed by " + service.Manager(runtime.GOOS)
						}
						fmt.Printf("Process:  running, PID %v (%s), health %s\n", p["pid"], kind, map[bool]string{true: "ok", false: "unreachable"}[p["healthy"] == true])
					} else {
						fmt.Println("Process:  not running")
						endpointNote = " (configured; the daemon of this home does not run)"
					}
				}
				printVersions(out["rpc"])
				fmt.Printf("Endpoint: %s%s\n", out["endpoint"], endpointNote)
				if online {
					fmt.Printf("RPC:      online · serverId=%v · sessions=%v · terminals=%v · uptime=%.0fs\n", st["serverId"], st["sessions"], st["terminals"], st["uptimeSec"])
				} else {
					fmt.Printf("RPC:      unreachable (%v)\n", rpcErr)
				}
				if web := webUIStatus(st); web.State != "" {
					fmt.Println("Web UI:   " + webUILine(web, fmt.Sprint(st["listenAddr"])))
				}
				if line := gcLine(st["gc"]); line != "" {
					fmt.Println("Cleanup:  " + line)
				}
				for _, k := range gcStatus(st["gc"]).MergedKept {
					fmt.Printf("Kept:     %s although %s is merged: %s\n", k.Path, k.PullRequest, k.Why())
				}
				if pages, ok := out["pages"].(*protocol.ControlPages); ok {
					if pages.Error != "" {
						fmt.Printf("Pages:    not open on %s (%s)\n", pages.Listen, pages.Error)
					}
					for _, p := range pages.URLs {
						fmt.Printf("Pages:    %s and %s (%s)\n", strings.TrimSuffix(p.URL, protocol.ControlPath)+protocol.FleetPath, protocol.ControlPath, p.Network)
					}
				}
				if binary, ok := out["pinnedBinary"]; ok {
					hint := ""
					if runtime.GOOS == "darwin" {
						hint = " (`kaji daemon swap --bundled` returns to the desktop app's own)"
					}
					fmt.Printf("Pinned:   %s%s\n", binary, hint)
				}
			})
			if rpcErr != nil {
				return fmt.Errorf("daemon unreachable (%w)", rpcErr)
			}
			return nil
		},
	}
}

// gcStatus reads the gc field of a daemon status, which an older daemon does not have.
func gcStatus(raw any) protocol.GCStatus {
	var st protocol.GCStatus
	if data, err := jsonv2.Marshal(raw, jsonv1.DefaultOptionsV1()); err == nil {
		_ = jsonv2.Unmarshal(data, &st, jsonv1.DefaultOptionsV1())
	}
	return st
}

// gcLine sums up the garbage collection of a daemon status reply; "" from a daemon without it.
func gcLine(raw any) string {
	if raw == nil {
		return ""
	}
	st := gcStatus(raw)
	at := func(t time.Time) string { return t.Local().Format("2006-01-02 15:04") }
	parts := []string{"nothing freed yet"}
	if last := st.LastFreed; last != nil {
		parts = []string{fmt.Sprintf("freed %s on %s, %s in total", protocol.FormatBytes(uint64(last.FreedBytes)), at(last.At), protocol.FormatBytes(uint64(st.TotalFreedBytes)))}
	}
	switch {
	case st.Running:
		parts = append(parts, "running now")
	case !st.Auto:
		parts = append(parts, "automatic collection is off (gc.auto)")
	case st.NextRunAt != nil:
		parts = append(parts, "next "+at(*st.NextRunAt))
	}
	if n := len(st.Errors); n > 0 {
		parts = append(parts, fmt.Sprintf("%d problem(s) in the last run: %s", n, st.Errors[0]))
	}
	return strings.Join(parts, " · ")
}

func newDaemonStopCmd() *cobra.Command {
	var timeoutSec, killTimeoutSec int
	var force, keepTerminals, whenIdle bool
	cmd := &cobra.Command{
		Use:   "stop",
		Short: "Stop the daemon (closing its terminals unless --keep-terminals)",
		RunE: func(cmd *cobra.Command, args []string) error {
			if force && keepTerminals {
				return errors.New("--force kills terminals; it cannot be combined with --keep-terminals")
			}
			host, err := cmdutil.RemoteHost()
			if err != nil {
				return err
			}
			if whenIdle && (force || host != "") {
				return errors.New("--when-idle works on a local daemon and without --force")
			}
			timeout := time.Duration(timeoutSec) * time.Second
			if whenIdle {
				release, err := holdForStop()
				if err != nil {
					return err
				}
				defer release()
			}
			requestShutdown := func(ctx context.Context, cl *client.Client) error {
				defer cl.Close()
				if keepTerminals && !cl.ServerInfo().Features.TerminalsSurviveRestart {
					return errors.New("this daemon cannot keep terminals running after it stops")
				}
				_, err := cl.ShutdownServer(ctx, keepTerminals)
				return err
			}
			if host != "" {
				if force {
					return errors.New("--force requires a local daemon; --host and $KAJI_HOST give no process authority")
				}
				ctx, cancel := context.WithTimeout(context.Background(), timeout)
				defer cancel()
				cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
				if err != nil {
					return err
				}
				if err := requestShutdown(ctx, cl); err != nil {
					return err
				}
				cmdutil.PrintOutput(map[string]any{"action": "shutdown_requested", "host": host}, func() {
					fmt.Println("Shutdown requested; remote process exit was not verified.")
				})
				return nil
			}
			res, err := control.Stop(cmdutil.FlagHome, control.StopOptions{
				Timeout:     timeout,
				Force:       force,
				KillTimeout: time.Duration(killTimeoutSec) * time.Second,
				RequestShutdown: func(ctx context.Context, inst control.Instance) error {
					cl, err := dialInstance(ctx, inst)
					if err != nil {
						return err
					}
					return requestShutdown(ctx, cl)
				},
			})
			if err != nil {
				return err
			}
			cmdutil.PrintOutput(res, func() {
				switch res.Action {
				case "not_running":
					fmt.Println("Daemon is not running.")
				case "killed":
					fmt.Printf("Daemon (PID %d) killed.\n", res.PID)
				default:
					fmt.Printf("Daemon (PID %d) stopped.\n", res.PID)
				}
			})
			return nil
		},
	}
	cmd.Flags().IntVar(&timeoutSec, "timeout", 15, "Graceful exit deadline in seconds")
	cmd.Flags().BoolVar(&force, "force", false, "Kill the daemon process if it does not exit in time")
	cmd.Flags().IntVar(&killTimeoutSec, "kill-timeout", 3, "Forced exit deadline in seconds")
	cmd.Flags().BoolVar(&whenIdle, "when-idle", false, "Stop only when that interrupts no session work; turns in worker processes go on and do not count")
	cmd.Flags().BoolVar(&keepTerminals, "keep-terminals", false, "Leave terminals running; the next daemon for this home takes them back")
	return cmd
}

// dialInstance connects to the daemon that control found for this home. DialClient would reach another one when $KAJI_HOST names it.
func dialInstance(ctx context.Context, inst control.Instance) (*client.Client, error) {
	wsURL := config.LocalWSURL(inst.ListenAddr)
	cl := client.New(client.Options{URL: wsURL, ClientType: protocol.ClientCLI, AuthToken: cmdutil.LocalAuthToken(wsURL)}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		return nil, err
	}
	return cl, nil
}

// holdForStop makes the local daemon hold new work for a stop, or fails while it runs work the stop would cut short. release lets the daemon take work again if it is still there. A daemon that is not running needs no hold.
func holdForStop() (release func(), err error) {
	inst, ok, err := control.Find(cmdutil.FlagHome)
	if err != nil {
		return nil, err
	}
	if !ok || !inst.Healthy {
		return func() {}, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cl, err := dialInstance(ctx, inst)
	if err != nil {
		return nil, err
	}
	if err := devrelease.Settle(ctx, cl); err != nil {
		cl.Close()
		if errors.Is(err, devrelease.ErrBusy) {
			return nil, fmt.Errorf("the daemon is %w", err)
		}
		return nil, err
	}
	return func() {
		if cl.Connected() {
			_ = devrelease.ReleaseGate(cl)
		}
		cl.Close()
	}, nil
}

func newDaemonRestartCmd() *cobra.Command {
	var timeoutSec int
	var killTerminals bool
	cmd := &cobra.Command{
		Use:   "restart",
		Short: "Restart the daemon process, keeping terminals unless --kill-terminals",
		RunE: func(cmd *cobra.Command, args []string) error {
			deadline := time.Now().Add(time.Duration(timeoutSec) * time.Second)
			ctx, cancel := context.WithDeadline(context.Background(), deadline)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return fmt.Errorf("daemon unreachable (%w)", err)
			}
			serverID := cl.ServerInfo().ServerID
			before, err := cl.DaemonStatus(ctx)
			if err != nil {
				cl.Close()
				return err
			}
			ack, err := cl.RestartServer(ctx, protocol.RestartServerRequest{Reason: "cli_restart", KillTerminals: killTerminals})
			cl.Close()
			if err != nil {
				return err
			}
			var lastErr error = errors.New("no replacement daemon observed")
			for time.Now().Before(deadline) {
				time.Sleep(200 * time.Millisecond)
				attempt, cancelAttempt := context.WithTimeout(ctx, 2*time.Second)
				next, err := cmdutil.DialClient(attempt, client.EventHandlers{})
				if err != nil {
					cancelAttempt()
					lastErr = err
					continue
				}
				st, err := next.DaemonStatus(attempt)
				next.Close()
				cancelAttempt()
				if err != nil {
					lastErr = err
					continue
				}
				if st["serverId"] != serverID {
					return fmt.Errorf("a different daemon (%v) answered after the restart", st["serverId"])
				}
				if st["startedAt"] != before["startedAt"] || st["pid"] != before["pid"] {
					cmdutil.PrintOutput(map[string]any{"action": "restarted", "previousPid": ack.PID, "pid": st["pid"], "startedAt": st["startedAt"]}, func() {
						fmt.Printf("Restarted daemon at %s (PID %d → %.0f).\n", cmdutil.ShownWSURL(), ack.PID, st["pid"])
					})
					return nil
				}
			}
			return fmt.Errorf("restart was acknowledged but no replacement was confirmed within %ds: %v", timeoutSec, lastErr)
		},
	}
	cmd.Flags().IntVar(&timeoutSec, "timeout", 60, "Replacement readiness deadline in seconds")
	cmd.Flags().BoolVar(&killTerminals, "kill-terminals", false, "Close every terminal instead of keeping them across the restart")
	return cmd
}

// restartRequiredConfigPaths are config.yaml keys a running daemon only reads at startup.
var restartRequiredConfigPaths = map[string]bool{"listen_addr": true}

func newDaemonReloadCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "reload",
		Short: "Reload config.yaml into the running daemon without restarting",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return fmt.Errorf("daemon unreachable (%w)", err)
			}
			defer cl.Close()
			before, err := cl.GetDaemonConfig(ctx)
			if err != nil {
				return err
			}
			after, err := cl.ReloadDaemonConfig(ctx)
			if err != nil {
				return err
			}
			applied, restart := diffConfigPaths(before, after)
			res := map[string]any{"appliedPaths": applied, "restartRequiredPaths": restart, "restartCommand": "kaji daemon restart"}
			cmdutil.PrintOutput(res, func() {
				fmt.Println("Configuration reloaded.")
				if len(applied) > 0 {
					fmt.Println("Applied: " + strings.Join(applied, ", "))
				}
				if len(restart) > 0 {
					fmt.Println("\nWarning: these changes require a daemon restart:")
					for _, p := range restart {
						fmt.Println("  " + p)
					}
					fmt.Println("\nRun: kaji daemon restart")
				}
			})
			return nil
		},
	}
}

// diffConfigPaths lists the top-level config.yaml keys that changed, split into those applied live and those needing a restart.
func diffConfigPaths(before, after protocol.DaemonConfig) (applied, restart []string) {
	bv, av := reflect.ValueOf(before), reflect.ValueOf(after)
	t := bv.Type()
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		name := strings.Split(f.Tag.Get("yaml"), ",")[0]
		if name == "" || name == "-" || name == "password_hash" {
			continue
		}
		if reflect.DeepEqual(bv.Field(i).Interface(), av.Field(i).Interface()) {
			continue
		}
		if restartRequiredConfigPaths[name] {
			restart = append(restart, name)
		} else {
			applied = append(applied, name)
		}
	}
	sort.Strings(applied)
	sort.Strings(restart)
	return applied, restart
}

func newDaemonLogsCmd() *cobra.Command {
	var lines int
	var follow bool
	cmd := &cobra.Command{
		Use:   "logs",
		Short: "Print the tail of the daemon log",
		RunE: func(cmd *cobra.Command, args []string) error {
			host, err := cmdutil.RemoteHost()
			if err != nil {
				return err
			}
			switch {
			case follow && host != "":
				return fmt.Errorf("--follow reads the log file of this computer and cannot follow the daemon at %s; run it there", host)
			case follow && cmdutil.StructuredOutput():
				return errors.New("--follow prints the log as plain text and has no structured output")
			}
			if host == "" {
				mgr, err := OpenExistingConfig("daemon logs")
				if err != nil {
					return err
				}
				if follow {
					ctx, stop := signal.NotifyContext(cmd.Context(), syscall.SIGINT, syscall.SIGTERM)
					defer stop()
					return followLog(ctx, mgr.LogPath(), lines, os.Stdout)
				}
				return printLocalLog(mgr.LogPath(), lines)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			res, err := cl.DaemonLogs(ctx, lines)
			if err != nil {
				return err
			}
			cmdutil.PrintOutput(res, func() {
				for _, l := range res.Lines {
					fmt.Println(l)
				}
			})
			return nil
		},
	}
	cmd.Flags().IntVarP(&lines, "lines", "n", 100, "Number of trailing lines")
	cmd.Flags().BoolVarP(&follow, "follow", "f", false, "Keep printing new lines (local daemon only)")
	return cmd
}

// logTailBytes bounds how far back the last lines of the log are looked for.
const logTailBytes = 1 << 20

func printLocalLog(path string, lines int) error {
	tail, err := config.TailFile(path, lines, logTailBytes)
	if err != nil {
		return err
	}
	cmdutil.PrintOutput(protocol.DaemonLogsResponse{Path: path, Lines: tail}, func() {
		for _, l := range tail {
			fmt.Println(l)
		}
	})
	return nil
}

// followLog copies the last lines of the log at path to out and then what the daemon adds, until ctx ends. Everything comes from one open file, so that no line falls between the tail and the rest or into a rotation.
func followLog(ctx context.Context, path string, lines int, out io.Writer) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	// f is reopened after a rotation, so close whichever file is current on return.
	defer func() { _ = f.Close() }()
	if err := seekLastLines(f, lines); err != nil {
		return err
	}
	ticker := time.NewTicker(300 * time.Millisecond)
	defer ticker.Stop()
	for {
		// Looked at before reading on: the daemon writes nothing more to a file that it has renamed.
		current, statErr := os.Stat(path)
		if _, err := io.Copy(out, f); err != nil {
			return err
		}
		if statErr == nil {
			open, err := f.Stat()
			if err != nil {
				return err
			}
			if !os.SameFile(open, current) {
				next, err := os.Open(path)
				if err == nil {
					_ = f.Close()
					f = next
					continue
				}
				if !errors.Is(err, os.ErrNotExist) {
					return err
				}
			} else if at, err := f.Seek(0, io.SeekCurrent); err != nil {
				return err
			} else if open.Size() < at {
				// Emptied in place.
				if _, err := f.Seek(0, io.SeekStart); err != nil {
					return err
				}
				continue
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

// seekLastLines moves f to the start of its last lines, not counting empty ones, or of all lines within logTailBytes when lines is not positive.
func seekLastLines(f *os.File, lines int) error {
	size, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		return err
	}
	start := max(size-logTailBytes, 0)
	tail := make([]byte, size-start)
	n, err := f.ReadAt(tail, start)
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	tail = tail[:n]
	from := 0
	if start > 0 {
		// The first line is cut.
		from = bytes.IndexByte(tail, '\n') + 1
	}
	at := len(tail)
	for left := lines; at > from && (lines <= 0 || left > 0); {
		line := max(from, bytes.LastIndexByte(tail[:at-1], '\n')+1)
		if len(bytes.TrimSpace(tail[line:at])) > 0 {
			left--
		}
		at = line
	}
	_, err = f.Seek(start+int64(at), io.SeekStart)
	return err
}

func newDaemonDiagnosticsCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "diagnostics",
		Short: "Print the daemon's redacted diagnostic report",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return fmt.Errorf("daemon unreachable (%w)", err)
			}
			defer cl.Close()
			report, err := cl.Diagnostics(ctx)
			if err != nil {
				return err
			}
			cmdutil.PrintOutput(protocol.DiagnosticsResponse{Diagnostic: report}, func() { fmt.Println(report) })
			return nil
		},
	}
}

func newDaemonProxyTestCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "proxy-test",
		Short: "Check that the daemon reaches the internet through the proxy in its config, and how long an answer takes",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout+15*time.Second, func(ctx context.Context, cl *client.Client) error {
				if !cl.ServerInfo().Features.ProxyTest {
					return errors.New("this daemon is too old to test its proxy: update it first")
				}
				res, err := cl.TestProxy(ctx)
				if err != nil {
					return err
				}
				if res.Error != "" {
					return fmt.Errorf("%s does not work: %s", res.Proxy, res.Error)
				}
				cmdutil.PrintOutput(res, func() {
					fmt.Printf("%s works: %s answered in %d ms\n", res.Proxy, res.Host, res.Milliseconds)
					if res.ExitAddress != "" {
						fmt.Printf("exit address: %s\n", strings.TrimSpace(res.ExitAddress+" "+res.ExitCountry))
					}
				})
				return nil
			})
		},
	}
}

func newDaemonConfigCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "config", Short: "Read or edit config.yaml with dotted keys (e.g. keep_awake, archive_finished_after, archive_failed_after, swarm_max_tasks, swarm_max_workers, swarm_max_cost_usd, swarm_max_minutes, providers.claude.enabled)"}
	getCmd := &cobra.Command{
		Use:   "get [path]",
		Short: "Print a config value, or the whole config",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			mgr, err := OpenExistingConfig("daemon config get")
			if err != nil {
				return err
			}
			path := ""
			if len(args) == 1 {
				path = args[0]
			}
			value, ok, err := mgr.GetConfigValue(path)
			if err != nil {
				return err
			}
			hasDefault := false
			if !ok {
				if value, hasDefault, err = mgr.DefaultConfigValue(path); err != nil {
					return err
				}
			}
			if config.IsSensitiveKey(path) && (ok || hasDefault) {
				value = "[redacted]"
			} else {
				value = config.RedactConfigValue(value)
			}
			res := map[string]any{"path": path, "set": ok, "value": value}
			if !ok {
				res["value"] = nil
				if hasDefault {
					res["default"] = value
				}
			}
			cmdutil.PrintOutput(res, func() {
				switch {
				case !ok && !hasDefault:
					fmt.Printf("%s is not set\n", path)
					return
				case !ok:
					// Apart from the value, so that a script reads the same as from a value that is set.
					fmt.Fprintf(os.Stderr, "%s is not set, so the default applies:\n", path)
				}
				switch value.(type) {
				case map[string]any, []any:
					b, _ := yaml.Marshal(value)
					fmt.Print(string(b))
				default:
					fmt.Println(value)
				}
			})
			return nil
		},
	}
	var literal bool
	setCmd := &cobra.Command{
		Use:   "set <path> <value>",
		Short: "Set a config value and apply it to a running daemon",
		Long:  "Set a config value and apply it to a running daemon. The value is read as YAML. The labels and taints of this host for automatic placement, and the addresses for pairing that it cannot know itself, are comma lists, and an empty value removes them.",
		Example: "  kaji daemon config set swarm_max_workers 4\n" +
			"  kaji daemon config set proxy.url http://127.0.0.1:7890\n" +
			"  kaji daemon config set worktrees.root ~/worktrees\n" +
			"  kaji daemon config set worktrees.branch_prefix mei/\n" +
			"  kaji daemon config set worktrees.base develop\n" +
			"  kaji daemon config set addresses mac.example.com,https://kaji.example.com\n" +
			"  kaji daemon config set placement.labels gpu=yes,zone=home\n" +
			"  kaji daemon config set placement.taints ci,team=web",
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			var value any = args[1]
			if !literal {
				value = config.ParseConfigScalar(args[1])
			}
			value, err := hostListValue(args[0], args[1], value)
			if err != nil {
				return err
			}
			err = editConfigAndApply(func(mgr *config.Manager) error {
				if value == nil {
					_, err := mgr.UnsetConfigValue(args[0])
					return err
				}
				_, err := mgr.SetConfigValue(args[0], value)
				return err
			})
			if why := config.SettingWithoutEffect(args[0]); err == nil && why != "" {
				fmt.Fprintln(os.Stderr, why)
			}
			return err
		},
	}
	setCmd.Flags().BoolVar(&literal, "string", false, "Store the value literally as a string")
	unsetCmd := &cobra.Command{
		Use:   "unset <path>",
		Short: "Remove a config value so its default applies",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return editConfigAndApply(func(mgr *config.Manager) error {
				_, err := mgr.UnsetConfigValue(args[0])
				return err
			})
		},
	}
	cmd.AddCommand(getCmd, setCmd, unsetCmd)
	return cmd
}

// hostListValue turns the comma lists of addresses, placement.labels and placement.taints into what config.yaml holds, or nil for an empty one. Every other value, and a map or list written as YAML, stays as it is.
func hostListValue(path, raw string, value any) (any, error) {
	switch value.(type) {
	case map[string]any, []any:
		return value, nil
	}
	switch strings.TrimSpace(path) {
	case "placement.labels":
		labels, err := protocol.ParseHostLabels(raw)
		if err != nil || len(labels) == 0 {
			return nil, err
		}
		return labels, nil
	case "addresses":
		addresses := strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == ' ' })
		if len(addresses) == 0 {
			return nil, nil
		}
		return addresses, nil
	case "placement.taints":
		taints, err := protocol.ParseHostTaints(raw)
		if err != nil || len(taints) == 0 {
			return nil, err
		}
		return taints, nil
	}
	return value, nil
}

// OpenLocalConfig opens config.yaml of this computer's home for the named command. With --host or $KAJI_HOST it would read or change a file the other daemon never sees and still report success.
func OpenLocalConfig(command string) (*config.Manager, error) {
	if err := refuseRemoteHost(command); err != nil {
		return nil, err
	}
	return config.Open(cmdutil.FlagHome)
}

// OpenExistingConfig is OpenLocalConfig for a command that reads what a home has, and makes none.
func OpenExistingConfig(command string) (*config.Manager, error) {
	if err := refuseRemoteHost(command); err != nil {
		return nil, err
	}
	if !config.Exists(cmdutil.FlagHome) {
		home, err := config.ResolveHomeDir(cmdutil.FlagHome)
		if err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("there is no Kaji home at %s; kaji daemon start makes one", home)
	}
	return config.Open(cmdutil.FlagHome)
}

// refuseRemoteHost rejects the named command, which acts on this computer, when --host or $KAJI_HOST names the daemon to use or --on a connected host.
func refuseRemoteHost(command string) error {
	host, err := cmdutil.RemoteHost()
	if err != nil {
		return err
	}
	if host != "" {
		return fmt.Errorf("%s only works on a local daemon (choose it with --home instead of --host or $KAJI_HOST)", command)
	}
	if cmdutil.FlagOn != "" {
		return fmt.Errorf("%s only works on the computer it runs on, not with --on: run it on %s", command, cmdutil.FlagOn)
	}
	return nil
}

// ApplyConfig reloads the edited config.yaml of a home into the daemon that runs for it. applied is false when none answers, and restart lists the changed keys that a daemon only reads when it starts.
func ApplyConfig(home string) (applied bool, restart []string, err error) {
	inst, ok, err := control.Find(home)
	if err != nil {
		return false, nil, err
	}
	// The record outlives a crash, and a busy daemon needs longer than Find gives it.
	if !ok || !inst.Healthy && !inst.Answers(10*time.Second) {
		return false, nil, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), cmdutil.RequestTimeout)
	defer cancel()
	cl, err := dialInstance(ctx, inst)
	if err != nil {
		return false, nil, fmt.Errorf("saved, but the running daemon could not be reached to apply it: %w", err)
	}
	defer cl.Close()
	before, gerr := cl.GetDaemonConfig(ctx)
	after, rerr := cl.ReloadDaemonConfig(ctx)
	if err := errors.Join(gerr, rerr); err != nil {
		return false, nil, fmt.Errorf("saved; reload failed: %w", err)
	}
	_, restart = diffConfigPaths(before, after)
	return true, restart, nil
}

// editConfigAndApply edits config.yaml for --home and then reloads it into the daemon when one is running.
func editConfigAndApply(edit func(*config.Manager) error) error {
	mgr, err := OpenLocalConfig("daemon config")
	if err != nil {
		return err
	}
	if err := edit(mgr); err != nil {
		return err
	}
	applied, restart, err := ApplyConfig(mgr.HomeDir())
	if err != nil {
		return err
	}
	res := map[string]any{"action": "saved", "applied": applied}
	if applied {
		res["restartRequiredPaths"] = restart
	}
	cmdutil.PrintOutput(res, func() {
		switch {
		case !applied:
			fmt.Println("Saved; not applied to a running daemon.")
		case len(restart) > 0:
			fmt.Printf("Saved and reloaded; restart required for: %s (run: kaji daemon restart)\n", strings.Join(restart, ", "))
		default:
			fmt.Println("Saved and applied.")
		}
	})
	return nil
}
