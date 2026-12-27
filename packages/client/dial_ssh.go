//go:build !js

package client

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"

	"github.com/coder/websocket"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
)

// SSHHTTPClient returns an HTTP client whose every connection runs `ssh -W` to the target's daemon port, with the loopback base URL to address it by.
func SSHHTTPClient(t sshtunnel.Target) (*http.Client, string, error) {
	return sshHTTPClient(context.Background(), t)
}

// sshHTTPClient lets ssh give up before the deadline of caller, which net/http does not pass on to DialContext.
func sshHTTPClient(caller context.Context, t sshtunnel.Target) (*http.Client, string, error) {
	t, err := t.Normalize()
	if err != nil {
		return nil, "", err
	}
	// No keep-alive: an idle pooled connection would keep its ssh process running.
	tr := &http.Transport{
		DisableKeepAlives: true,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			if deadline, ok := caller.Deadline(); ok {
				var cancel context.CancelFunc
				ctx, cancel = context.WithDeadline(ctx, deadline)
				defer cancel()
			}
			return sshtunnel.DialContext(ctx, t)
		},
	}
	return &http.Client{Transport: tr}, fmt.Sprintf("http://127.0.0.1:%d", t.DaemonPort), nil
}

// sshDialOptions resolves an ssh:// daemon URL to the WebSocket URL and dial options that reach it through the system ssh client.
func sshDialOptions(ctx context.Context, rawURL string) (string, *websocket.DialOptions, error) {
	t, err := sshtunnel.ParseURI(rawURL)
	if err != nil {
		return "", nil, err
	}
	hc, base, err := sshHTTPClient(ctx, t)
	if err != nil {
		return "", nil, err
	}
	return strings.Replace(base, "http://", "ws://", 1) + "/ws", &websocket.DialOptions{HTTPClient: hc}, nil
}

// sshDialError names the SSH host instead of the loopback address its daemon listens on, and leads with ssh's own reason when it has one.
func sshDialError(rawURL string, err error) error {
	host := protocol.URLWithoutPassword(strings.TrimSpace(rawURL))
	var failed *sshtunnel.BootstrapError
	if errors.As(err, &failed) {
		return fmt.Errorf("dial %s: %w", host, failed)
	}
	return fmt.Errorf("dial %s: %w", host, err)
}
