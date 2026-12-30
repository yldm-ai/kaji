//go:build !js && !ios && !android

package state

import (
	"context"

	"github.com/yldm-ai/kaji/apps/internal/system/localdaemon"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/release/backendrelease"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
)

func startSSHProxy(t sshtunnel.Target) (sshProxy, error) {
	p, err := sshtunnel.Start(sshtunnel.AskingFirst(context.Background(), t))
	if err != nil {
		return nil, err
	}
	return p, nil
}

func unknownSSHHostKey(ctx context.Context, t sshtunnel.Target, trusted sshtunnel.HostKey) (sshtunnel.HostKey, error) {
	return sshtunnel.UnknownHostKey(ctx, t, trusted)
}

func signInSSHOnce(ctx context.Context, t sshtunnel.Target, password string) error {
	return sshtunnel.SignInOnce(ctx, t, password)
}

// SSHHostsSupported reports whether this build can reach hosts over SSH (it runs the system ssh client).
func SSHHostsSupported() bool { return true }

// runSSHBootstrap sets up kaji on an SSH host with opts.Version: it streams the active CLI to hosts of this platform and otherwise uses the remote_install templates of this machine's config or the official release. It never replaces a newer kaji on the host.
func runSSHBootstrap(ctx context.Context, home string, opts sshtunnel.BootstrapOptions, onEvent func(sshtunnel.BootstrapEvent)) error {
	mgr, err := config.Open(home)
	if err != nil {
		return err
	}
	ri := mgr.Config().RemoteInstall
	opts.URLTemplate, opts.ChecksumURLTemplate = ri.URLTemplate, ri.ChecksumURLTemplate
	opts.Release = backendrelease.ForHost(home, opts.Version)
	opts.Downgrade = backendrelease.Downgrade
	if cli := localdaemon.ActiveCLI(home); cli != "" {
		opts.Local, _ = sshtunnel.LocalCLI(cli, opts.Version)
	}
	opts.Target = sshtunnel.AskingFirst(ctx, opts.Target)
	_, err = sshtunnel.Bootstrap(ctx, opts, onEvent)
	return err
}
