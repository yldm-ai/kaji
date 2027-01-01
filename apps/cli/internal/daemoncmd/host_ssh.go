//go:build !js

package daemoncmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"runtime"
	"syscall"
	"time"

	jsonv2 "github.com/go-json-experiment/json"
	jsonv1 "github.com/go-json-experiment/json/v1"
	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/release/backendrelease"
	"github.com/yldm-ai/kaji/packages/daemon/release/rollout"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
	"golang.org/x/term"
)

// bootstrapTimeout bounds one SSH host setup, a download on a slow link included.
const bootstrapTimeout = 10 * time.Minute

// NewVersionCmd prints the CLI's version and platform; SSH host setup reads it on the remote host as `kaji version --json`.
func NewVersionCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the kaji version",
		RunE: func(cmd *cobra.Command, args []string) error {
			sum, err := server.ExecutableSHA256()
			if err != nil {
				return err
			}
			b := cliBuild()
			v := map[string]any{"version": b.Version, "channel": b.Channel, "commit": b.Commit, "os": runtime.GOOS, "arch": runtime.GOARCH, "protocol": protocol.ProtocolVersion, "minProtocol": protocol.MinProtocolVersion, "sha256": sum}
			cmdutil.PrintOutput(v, func() { fmt.Println(VersionLine()) })
			return nil
		},
	}
}

// sshTargetFlags are the SSH host options shared by `host install` and `host add --ssh`.
type sshTargetFlags struct {
	sshPort, daemonPort int
}

func (f *sshTargetFlags) register(cmd *cobra.Command) {
	cmd.Flags().IntVar(&f.sshPort, "ssh-port", 0, "SSH port (default from ssh config, 22)")
	cmd.Flags().IntVar(&f.daemonPort, "daemon-port", 0, "Remote daemon port (default 6767)")
}

func (f *sshTargetFlags) target(raw string) (sshtunnel.Target, error) {
	t, err := sshtunnel.ParseURI(raw)
	if err != nil {
		return t, err
	}
	if f.sshPort != 0 {
		t.SSHPort = f.sshPort
	}
	if f.daemonPort != 0 {
		t.DaemonPort = f.daemonPort
	}
	return t.Normalize()
}

// runSSHBootstrap installs, updates and starts kaji on an SSH host, streaming this CLI when the host has the same platform and otherwise using config.yaml's remote_install templates, the build of a rollout on this computer or the official release. A newer kaji on the host stays unless downgrade is set.
func runSSHBootstrap(t sshtunnel.Target, asService, force, downgrade bool) error {
	if err := cmdutil.ValidateStreamFormat("installing kaji on a host"); err != nil {
		return err
	}
	mgr, err := config.Open(cmdutil.FlagHome)
	if err != nil {
		return err
	}
	ri := mgr.Config().RemoteInstall
	opts := sshtunnel.BootstrapOptions{Target: t, Version: server.Version, URLTemplate: ri.URLTemplate, ChecksumURLTemplate: ri.ChecksumURLTemplate, Release: rollout.ForHost(cmdutil.FlagHome, server.Version), Service: asService, Force: force}
	if !downgrade {
		opts.Downgrade = backendrelease.Downgrade
	}
	if exe, err := os.Executable(); err == nil {
		opts.Local, _ = sshtunnel.LocalCLI(exe, server.Version)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, bootstrapTimeout)
	defer cancel()
	jsonOut := cmdutil.OutputFormat() == cmdutil.FormatJSON
	onEvent := func(ev sshtunnel.BootstrapEvent) {
		if jsonOut {
			b, _ := jsonv2.Marshal(ev, jsonv1.DefaultOptionsV1())
			fmt.Fprintln(cmdutil.Stdout, string(b))
			return
		}
		switch ev.Kind {
		case "progress":
			fmt.Fprintln(cmdutil.Stdout, "→ "+ev.Message)
		case "ready":
			fmt.Fprintf(cmdutil.Stdout, "Kaji %s is running on %s (daemon port %d)\n", ev.Message, t.Host, t.DaemonPort)
		case "log":
			fmt.Fprintln(cmdutil.Stdout, "  "+ev.Message)
		}
	}
	if cmdutil.StructuredOutput() || !term.IsTerminal(int(os.Stdin.Fd())) {
		_, err = sshtunnel.Bootstrap(ctx, opts, onEvent)
		return err
	}
	opts.Target = sshtunnel.AskingFirst(ctx, t)
	return letIn(ctx, t, askAtTerminal{}, func() error {
		_, err := sshtunnel.Bootstrap(ctx, opts, onEvent)
		return err
	})
}

// sshAsker is the person who can let this computer in to a new host.
type sshAsker interface {
	trusts(key sshtunnel.HostKey) bool
	password(host string) (string, error)
}

type askAtTerminal struct{}

func (askAtTerminal) trusts(key sshtunnel.HostKey) bool {
	fmt.Fprintf(os.Stderr, "This computer does not know %s yet. Compare its key before you trust it:\n  %s %s\n", key.Host, key.Type, key.Fingerprint)
	return cmdutil.Confirm("Trust it?")
}

func (askAtTerminal) password(host string) (string, error) {
	fmt.Fprintf(os.Stderr, "%s does not take a key of this computer. The SSH password installs one there; it is used once and not saved.\nSSH password (empty to give up): ", host)
	b, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Fprintln(os.Stderr)
	return string(b), err
}

// letIn runs work, and again after the person asked has trusted a key that it met or given the password of a host that did not let this computer in.
func letIn(ctx context.Context, t sshtunnel.Target, person sshAsker, work func() error) error {
	signedIn := false
	for {
		err := work()
		var failed *sshtunnel.BootstrapError
		if !errors.As(err, &failed) {
			return err
		}
		switch {
		case failed.Code == sshtunnel.ErrHostKeyUnverified:
			key, asked := sshtunnel.UnknownHostKey(ctx, t, sshtunnel.HostKey{})
			if asked != nil {
				return asked
			}
			if key == (sshtunnel.HostKey{}) {
				return err
			}
			for key != (sshtunnel.HostKey{}) {
				if !person.trusts(key) {
					return err
				}
				next, asked := sshtunnel.UnknownHostKey(ctx, t, key)
				if asked != nil {
					return asked
				}
				if next == key {
					return err
				}
				key = next
			}
		case failed.Code == sshtunnel.ErrAuthFailed && !signedIn:
			for !signedIn {
				password, asked := person.password(t.Host)
				if asked != nil {
					return asked
				}
				if password == "" {
					return err
				}
				asked = sshtunnel.SignInOnce(ctx, t, password)
				var refused *sshtunnel.BootstrapError
				if errors.As(asked, &refused) && refused.Code == sshtunnel.ErrAuthFailed {
					fmt.Fprintln(cmdutil.Stderr, "Not accepted: "+refused.Detail)
					continue
				}
				if asked != nil {
					return asked
				}
				signedIn = true
			}
		default:
			return err
		}
	}
}

// newHostInstallCmd installs or upgrades kaji on an SSH host and starts its daemon (Cindy installer.ts, Orca ssh-host-server-on-connect.ts).
func newHostInstallCmd() *cobra.Command {
	var tf sshTargetFlags
	var asService, force, downgrade bool
	cmd := &cobra.Command{
		Use:   "install <ssh-host>",
		Short: "Install or upgrade kaji on an SSH host and start its daemon (ssh config alias, [user@]host or ssh:// URI)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			t, err := tf.target(args[0])
			if err != nil {
				return err
			}
			return runSSHBootstrap(t, asService, force, downgrade)
		},
	}
	tf.register(cmd)
	cmd.Flags().BoolVar(&asService, "service", false, "Run the remote daemon as a launchd/systemd user service")
	cmd.Flags().BoolVar(&force, "force", false, "Upgrade even when that interrupts work the remote daemon runs")
	cmd.Flags().BoolVar(&downgrade, "downgrade", false, "Replace a newer kaji on the host with this version")
	return cmd
}
