//go:build !js

package daemoncmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/release/devrelease"
	"github.com/yldm-ai/kaji/packages/daemon/release/selfupdate"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/daemon/system/control"
	"github.com/yldm-ai/kaji/packages/daemon/system/service"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// SwapOptions configures a zero-UI-restart backend daemon swap.
type SwapOptions struct {
	Home      string
	Binary    string
	Target    devrelease.DaemonTarget
	SkipProbe bool
	Force     bool
	Timeout   time.Duration
	// Bundled marks Binary as the desktop app's own CLI: the home's selection is cleared instead of pointing at it.
	Bundled bool
}

// SwapResult summarizes the outcome of SwapDaemon.
type SwapResult struct {
	Action          string `json:"action"` // "swapped" | "started" | "already_running"
	PreviousPID     int    `json:"previousPid,omitempty"`
	PreviousVersion string `json:"previousVersion,omitempty"`
	PID             int    `json:"pid"`
	Version         string `json:"version"`
	Listen          string `json:"listen"`
	Binary          string `json:"binary"`
	ReleaseID       string `json:"releaseId,omitempty"`
	RolledBack      bool   `json:"rolledBack,omitempty"`
	LogPath         string `json:"logPath,omitempty"`
}

func newDaemonSwapCmd(bundledCLI func(home string) (string, error)) *cobra.Command {
	var force, bundled bool
	var timeoutSec int
	cmd := &cobra.Command{
		Use:   "swap <binary> | --bundled",
		Short: "Hot-swap the running local daemon to another kaji-cli binary without restarting the UI",
		Long:  "Hot-swap the running local daemon to another kaji-cli binary without restarting the UI. The binary stays selected for this home until the desktop app brings a newer one. --bundled goes back to the CLI of the running desktop app and clears the selection; choose the app with --app and --channel.",
		Args: func(cmd *cobra.Command, args []string) error {
			if bundled == (len(args) > 0) || len(args) > 1 {
				return errors.New("supply either one binary or --bundled")
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := refuseRemoteHost("daemon swap"); err != nil {
				return err
			}
			var binary string
			if bundled {
				home, err := config.ResolveHomeDir(cmdutil.FlagHome)
				if err != nil {
					return err
				}
				if binary, err = bundledCLI(home); err != nil {
					return err
				}
			} else {
				binary = args[0]
			}
			ctx, cancel := cmdutil.SignalContext()
			defer cancel()
			res, err := SwapDaemon(ctx, SwapOptions{
				Home:    cmdutil.FlagHome,
				Binary:  binary,
				Bundled: bundled,
				Force:   force,
				Timeout: time.Duration(timeoutSec) * time.Second,
			})
			if err != nil {
				return err
			}
			cmdutil.PrintOutput(res, func() {
				if res.Action == "swapped" {
					fmt.Printf("Swapped daemon on %s: PID %d (%s) -> PID %d (%s)\nBinary: %s\n", res.Listen, res.PreviousPID, res.PreviousVersion, res.PID, res.Version, res.Binary)
				} else if res.Action == "already_running" {
					fmt.Printf("Already running on %s: PID %d (%s)\nBinary: %s\n", res.Listen, res.PID, res.Version, res.Binary)
				} else {
					fmt.Printf("Started daemon on %s: PID %d (%s)\nBinary: %s\n", res.Listen, res.PID, res.Version, res.Binary)
				}
			})
			return nil
		},
	}
	cmd.Flags().BoolVar(&bundled, "bundled", false, "Return to the CLI bundled with the running desktop app (macOS)")
	cmd.Flags().BoolVar(&force, "force", false, "Skip the idle check and swap immediately even if tasks are running")
	cmd.Flags().IntVar(&timeoutSec, "timeout", int(control.DefaultStartTimeout/time.Second), "Readiness deadline in seconds")
	return cmd
}

func newDaemonUpgradeCmd() *cobra.Command {
	var from, ref string
	var force bool
	var timeoutSec int
	cmd := &cobra.Command{
		Use:   "upgrade",
		Short: "Build only the backend daemon from a Kaji repo and hot-swap it without restarting the UI",
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := refuseRemoteHost("daemon upgrade"); err != nil {
				return err
			}
			if from == "" {
				return errors.New("--from <repo> is required")
			}
			ctx, cancel := cmdutil.SignalContext()
			defer cancel()
			res, err := UpgradeDaemonFromRepo(ctx, cmdutil.FlagHome, from, ref, force, time.Duration(timeoutSec)*time.Second)
			if err != nil {
				return err
			}
			cmdutil.PrintOutput(res, func() {
				if res.Action == "swapped" {
					fmt.Printf("Upgraded daemon on %s: PID %d (%s) -> PID %d (%s)\nRelease: %s\n", res.Listen, res.PreviousPID, res.PreviousVersion, res.PID, res.Version, res.ReleaseID)
				} else {
					fmt.Printf("Built and started daemon on %s: PID %d (%s)\nRelease: %s\n", res.Listen, res.PID, res.Version, res.ReleaseID)
				}
			})
			return nil
		},
	}
	cmd.Flags().StringVar(&from, "from", "", "Path to a local Kaji Git repository")
	cmd.Flags().StringVar(&ref, "ref", "HEAD", "Git ref or commit to build")
	cmd.Flags().BoolVar(&force, "force", false, "Skip the idle check and swap immediately even if tasks are running")
	cmd.Flags().IntVar(&timeoutSec, "timeout", int(control.DefaultStartTimeout/time.Second), "Readiness deadline in seconds")
	_ = cmd.MarkFlagRequired("from")
	return cmd
}

// UpgradeDaemonFromRepo builds kaji-cli from repo@ref using PackDaemon, probes it via ProbeDaemon, and hot-swaps the running daemon.
func UpgradeDaemonFromRepo(ctx context.Context, home, repoDir, ref string, force bool, timeout time.Duration) (SwapResult, error) {
	if ref == "" {
		ref = "HEAD"
	}
	repo, _, err := devrelease.Resolve(ctx, repoDir, ref)
	if err != nil {
		return SwapResult{}, err
	}
	store, err := devrelease.DaemonStore(home)
	if err != nil {
		return SwapResult{}, err
	}
	store.Force = force
	id, err := store.PackDaemon(ctx, repo, ref)
	if err != nil {
		return SwapResult{}, err
	}
	if err := store.ProbeDaemon(ctx, id); err != nil {
		return SwapResult{}, err
	}
	m, err := store.VerifyDaemon(id)
	if err != nil {
		return SwapResult{}, err
	}
	bin := devrelease.Binary(store.Release(id), "kaji-cli")
	return SwapDaemon(ctx, SwapOptions{
		Home:      home,
		Binary:    bin,
		SkipProbe: true,
		Force:     force,
		Timeout:   timeout,
		Target: devrelease.DaemonTarget{
			ID:          id,
			Binary:      bin,
			SHA256:      m.Server,
			Revision:    m.Revision,
			Version:     devrelease.Version(m),
			Repo:        repo,
			Protocol:    m.Protocol,
			MinProtocol: m.MinProtocol,
		},
	})
}

// SwapDaemon validates/probes opts.Binary, freezes the running daemon (unless Force), persists selected.json (or clears it for a bundled binary),
// stops the old daemon keeping PTY terminals alive, starts the new binary on the same listen address, and rolls back on failure. A daemon that launchd or systemd runs becomes the new binary itself if it can.
func SwapDaemon(ctx context.Context, opts SwapOptions) (SwapResult, error) {
	home, err := config.ResolveHomeDir(opts.Home)
	if err != nil {
		return SwapResult{}, err
	}
	bin, err := filepath.Abs(opts.Binary)
	if err != nil {
		return SwapResult{}, err
	}
	info, err := os.Stat(bin)
	if err != nil || info.IsDir() {
		return SwapResult{}, fmt.Errorf("invalid daemon binary %s", bin)
	}
	sum, err := devrelease.Digest(bin)
	if err != nil {
		return SwapResult{}, err
	}
	target := opts.Target
	target.Binary = bin
	target.SHA256 = sum
	if target.Protocol == 0 {
		target.Protocol, target.MinProtocol = protocol.ProtocolVersion, protocol.MinProtocolVersion
	}

	if !opts.SkipProbe {
		probed, err := devrelease.ProbeBinary(ctx, bin)
		if err != nil {
			return SwapResult{}, fmt.Errorf("probe %s: %w", bin, err)
		}
		if target.Version == "" {
			target.Version = probed.Version
		}
		target.Protocol, target.MinProtocol = probed.ProtocolVersion, probed.MinProtocolVersion
	}

	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = control.DefaultStartTimeout
	}

	mgr, err := config.Open(home)
	if err != nil {
		return SwapResult{}, err
	}
	if err := store.CheckReadable(mgr.HomeDir()); err != nil {
		return SwapResult{}, err
	}
	logPath := mgr.LogPath()

	prevSel, _ := devrelease.LoadDaemonSelection(home)

	inst, running, err := control.Find(home)
	if err != nil {
		return SwapResult{LogPath: logPath}, err
	}

	if opts.Bundled && running && inst.Healthy && inst.BuildSHA256 == sum {
		if err := devrelease.SaveDaemonSelection(home, devrelease.DaemonSelection{}); err != nil {
			return SwapResult{LogPath: logPath}, fmt.Errorf("clear daemon selection: %w", err)
		}
		return SwapResult{Action: "already_running", PID: inst.PID, Version: inst.Version, Listen: inst.ListenAddr, Binary: bin, LogPath: logPath}, nil
	}

	var args []string
	var webErr error
	if running {
		if inst.ListenAddr != "" {
			args = append(args, "--listen", inst.ListenAddr)
		}
		if inst.DesktopManaged {
			args = append(args, "--desktop-managed")
		}
		var web []string
		if web, webErr = inst.WebUIArgs(); webErr != nil {
			fmt.Fprintf(os.Stderr, "Warning: %v\n", webErr)
		}
		args = append(args, web...)
	}

	var liveClient *client.Client
	if running && inst.Healthy {
		wsURL := config.LocalWSURL(inst.ListenAddr)
		cl := client.New(client.Options{
			URL:        wsURL,
			ClientType: protocol.ClientCLI,
			AuthToken:  config.ReadLocalCredentialForTarget(home, wsURL),
		}, client.EventHandlers{})
		cctx, ccancel := context.WithTimeout(ctx, 10*time.Second)
		cerr := cl.Connect(cctx)
		ccancel()
		if cerr == nil {
			liveClient = cl
			defer cl.Close()
		}
	}

	if running && inst.Healthy && !opts.Force {
		if liveClient == nil {
			return SwapResult{LogPath: logPath}, errors.New("could not connect to running daemon to verify idle state; rerun with --force to swap anyway")
		}
		fctx, fcancel := context.WithTimeout(ctx, 15*time.Second)
		ferr := devrelease.Settle(fctx, liveClient)
		fcancel()
		if ferr != nil {
			if errors.Is(ferr, devrelease.ErrBusy) {
				return SwapResult{LogPath: logPath}, fmt.Errorf("daemon is busy (%w); wait for tasks to settle or rerun with --force", ferr)
			}
			return SwapResult{LogPath: logPath}, fmt.Errorf("prepare daemon for swap: %w", ferr)
		}
	}

	// It would keep its arguments, with which it cannot start when the folder of the web app is gone.
	if inst.ServiceManaged && liveClient != nil && webErr == nil && runsAsService(home) {
		next, done, err := swapInPlace(ctx, home, liveClient, inst, target)
		if err == nil && done && opts.Bundled {
			err = devrelease.SaveDaemonSelection(home, devrelease.DaemonSelection{})
		}
		if err != nil {
			return SwapResult{LogPath: logPath}, fmt.Errorf("%w; see %s", err, logPath)
		}
		if done {
			return SwapResult{Action: "swapped", PreviousPID: inst.PID, PreviousVersion: inst.Version, PID: next.PID, Version: next.Version, Listen: next.ListenAddr, Binary: bin, ReleaseID: target.ID, LogPath: logPath}, nil
		}
	}

	if opts.Bundled {
		err = devrelease.SaveDaemonSelection(home, devrelease.DaemonSelection{})
	} else {
		_, err = devrelease.SelectDaemon(home, target)
	}
	if err != nil {
		if liveClient != nil && !opts.Force {
			_ = devrelease.ReleaseGate(liveClient)
		}
		return SwapResult{LogPath: logPath}, fmt.Errorf("persist daemon selection: %w", err)
	}

	if running {
		_, err := control.Stop(home, control.StopOptions{
			Timeout: 15 * time.Second,
			Force:   opts.Force,
			RequestShutdown: func(sctx context.Context, cur control.Instance) error {
				if liveClient != nil {
					_, serr := liveClient.ShutdownServer(sctx, true)
					return serr
				}
				wsURL := config.LocalWSURL(cur.ListenAddr)
				cl := client.New(client.Options{
					URL:        wsURL,
					ClientType: protocol.ClientCLI,
					AuthToken:  config.ReadLocalCredentialForTarget(home, wsURL),
				}, client.EventHandlers{})
				if derr := cl.Connect(sctx); derr != nil {
					return derr
				}
				defer cl.Close()
				_, serr := cl.ShutdownServer(sctx, true)
				return serr
			},
		})
		if err != nil {
			_ = devrelease.SaveDaemonSelection(home, prevSel)
			if liveClient != nil && !opts.Force {
				_ = devrelease.ReleaseGate(liveClient)
			}
			return SwapResult{LogPath: logPath}, fmt.Errorf("stop current daemon (pid %d): %w", inst.PID, err)
		}
		if inst.ServiceManaged {
			fmt.Fprintf(os.Stderr, "Warning: the daemon does not run under %s any more, so nothing starts it again when it ends. `kaji daemon service install` changes that.\n", service.Manager(runtime.GOOS))
		}
	}

	started, err := control.Start(control.StartOptions{
		Home:    home,
		Binary:  bin,
		Args:    args,
		Timeout: timeout,
	})
	if err == nil {
		action := "started"
		if running {
			action = "swapped"
		}
		return SwapResult{
			Action:          action,
			PreviousPID:     inst.PID,
			PreviousVersion: inst.Version,
			PID:             started.Instance.PID,
			Version:         started.Instance.Version,
			Listen:          started.Instance.ListenAddr,
			Binary:          bin,
			ReleaseID:       target.ID,
			LogPath:         logPath,
		}, nil
	}

	startErr := err
	_, _ = control.Stop(home, control.StopOptions{Timeout: 3 * time.Second, Force: true})
	_ = devrelease.SaveDaemonSelection(home, prevSel)

	if running && canRollBackBinary(inst.Executable, bin) {
		rb, rbErr := control.Start(control.StartOptions{
			Home:    home,
			Binary:  inst.Executable,
			Args:    args,
			Timeout: timeout,
		})
		if rbErr == nil {
			return SwapResult{
				Action:          "rolled_back",
				PreviousPID:     inst.PID,
				PreviousVersion: inst.Version,
				PID:             rb.Instance.PID,
				Version:         rb.Instance.Version,
				Listen:          rb.Instance.ListenAddr,
				Binary:          inst.Executable,
				RolledBack:      true,
				LogPath:         logPath,
			}, fmt.Errorf("new daemon failed to start (%v); rolled back to %s (pid %d); see %s", startErr, inst.Version, rb.Instance.PID, logPath)
		}
		return SwapResult{LogPath: logPath}, fmt.Errorf("new daemon failed to start (%v), and rollback to %s failed (%v); see %s", startErr, inst.Executable, rbErr, logPath)
	}
	return SwapResult{LogPath: logPath}, fmt.Errorf("new daemon failed to start (%v); see %s", startErr, logPath)
}

// runsAsService reports whether launchd or systemd runs the daemon of home now. The daemon's own mark can be older than a swap that took it away from them. It is replaced in tests.
var runsAsService = func(home string) bool {
	return service.InstalledHome() == home && service.GetStatus().Running
}

// inPlaceTimeout covers the rehearsal and the start of a build with a large database, and the way back.
const inPlaceTimeout = 5 * time.Minute

// swapInPlace has the daemon inst become target in its own process, as an update does, so that launchd or systemd goes on running it. done is false, without an error, when inst runs on as before: it or target is too old for that.
func swapInPlace(ctx context.Context, home string, cl *client.Client, inst control.Instance, target devrelease.DaemonTarget) (next control.Instance, done bool, err error) {
	if !cl.ServerInfo().Features.DaemonVersion {
		return inst, false, nil
	}
	before, err := cl.DaemonVersions(ctx)
	if err != nil || before.Managed || selfupdate.Offer(home, target) != nil || cl.DaemonVersionAction(ctx, protocol.DaemonDeploy) != nil {
		return inst, false, nil
	}
	ctx, cancel := context.WithTimeout(ctx, inPlaceTimeout)
	defer cancel()
	for {
		select {
		case <-ctx.Done():
			return inst, true, fmt.Errorf("the daemon did not say whether it became %s: %w", target.Version, ctx.Err())
		case <-time.After(100 * time.Millisecond):
		}
		now, ok, err := control.Find(home)
		if err != nil || !ok || !now.Healthy {
			continue
		}
		cl, err := devrelease.Connect(ctx, home, now)
		if err != nil {
			continue
		}
		st, err := cl.DaemonVersions(ctx)
		cl.Close()
		r := st.Rollout
		if err != nil || r == nil || r.State == protocol.RolloutRunning || before.Rollout != nil && r.StartedAt.Equal(before.Rollout.StartedAt) {
			continue
		}
		// The port stays open while the daemon changes, so the next one may have answered for the record of the last one. It writes its own before it answers.
		if now, ok, err = control.Find(home); err != nil || !ok {
			continue
		}
		switch {
		case r.State == protocol.RolloutDone:
			return now, true, nil
		case now.StartedAt.Equal(inst.StartedAt):
			return inst, false, nil
		default:
			return now, true, fmt.Errorf("new daemon failed to start (%s); went back to %s", r.Error, now.Version)
		}
	}
}

func canRollBackBinary(prevExe, failedBinary string) bool {
	if prevExe == "" {
		return false
	}
	a, errA := os.Stat(prevExe)
	if errA != nil || a.IsDir() {
		return false
	}
	b, errB := os.Stat(failedBinary)
	if errB != nil {
		return true
	}
	return !os.SameFile(a, b)
}
