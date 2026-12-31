package client

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/coder/websocket"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
	"github.com/yldm-ai/kaji/packages/relay/anytls"
)

const readLimit = 16 * 1024 * 1024

// DialTransport opens a WebSocket to a daemon. An ssh:// URL (sshtunnel.ParseURI) reaches the daemon through the system ssh client, an anytls:// URL (anytls.ParseURI) through an AnyTLS server.
func DialTransport(ctx context.Context, rawURL string) (relay.Transport, error) {
	dialURL := rawURL
	var opts *websocket.DialOptions
	var err error
	viaSSH := strings.HasPrefix(strings.TrimSpace(rawURL), "ssh://")
	switch {
	case viaSSH:
		dialURL, opts, err = sshDialOptions(ctx, rawURL)
	case anytls.IsURI(rawURL):
		dialURL, opts, err = anyTLSDialOptions(rawURL)
	default:
		opts = directDialOptions()
	}
	if err != nil {
		return nil, err
	}
	if viaSSH {
		conn, _, err := websocket.Dial(ctx, dialURL, opts)
		if err != nil {
			return nil, sshDialError(rawURL, err)
		}
		conn.SetReadLimit(readLimit)
		return relay.RawTransport{Conn: conn}, nil
	}
	return dialWebSocket(ctx, dialURL, "", opts)
}

// HostNameError reports that a daemon answered and does not know itself by the name it was called by. It refuses such calls because a web page can point a name of its own at it.
type HostNameError struct {
	Name string
	err  error
}

func (e *HostNameError) Error() string {
	return fmt.Sprintf("the computer does not know itself as %q; use its IP address, or on that computer add the name to \"hostnames\" in config.yaml", e.Name)
}

func (e *HostNameError) Unwrap() error { return e.err }

// refusesHostName reads the start of the answer, which websocket.Dial keeps for that.
func refusesHostName(resp *http.Response) bool {
	if resp == nil || resp.StatusCode != http.StatusForbidden || resp.Body == nil {
		return false
	}
	start := make([]byte, len(protocol.HostNameRefusal))
	_, err := io.ReadFull(resp.Body, start)
	return err == nil && string(start) == protocol.HostNameRefusal
}

func hostOf(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	return u.Hostname()
}

// dialWebSocket upgrades the connection to a Noise NK E2EE transport when daemonKey (the daemon's base64 X25519 public key) is set.
func dialWebSocket(ctx context.Context, dialURL, daemonKey string, opts *websocket.DialOptions) (relay.Transport, error) {
	conn, resp, err := websocket.Dial(ctx, dialURL, opts)
	if err != nil {
		if refusesHostName(resp) {
			err = &HostNameError{Name: hostOf(dialURL), err: err}
		}
		return nil, fmt.Errorf("dial %s: %w", protocol.URLWithoutPassword(dialURL), err)
	}
	conn.SetReadLimit(readLimit)
	if daemonKey == "" {
		return relay.RawTransport{Conn: conn}, nil
	}
	pubKey, err := relay.DecodeKeyBase64(daemonKey)
	if err != nil {
		_ = conn.CloseNow()
		return nil, fmt.Errorf("decode daemon public key: %w", err)
	}
	st, err := relay.HandshakeClient(ctx, conn, pubKey)
	if err != nil {
		_ = conn.CloseNow()
		return nil, fmt.Errorf("noise nk handshake: %w", err)
	}
	return st, nil
}

func (c *Client) helloClientInfo() *protocol.HelloClientInfo {
	if c.opts.ClientName == "" && c.opts.Platform == "" {
		return nil
	}
	info := &protocol.HelloClientInfo{Name: c.opts.ClientName, Platform: c.opts.Platform, Computer: c.opts.Computer}
	if c.opts.Language != nil {
		info.Language = c.opts.Language()
	}
	return info
}
