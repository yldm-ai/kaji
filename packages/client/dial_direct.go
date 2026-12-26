//go:build !js

package client

import (
	"context"
	"net"
	"net/http"

	"github.com/coder/websocket"
	"github.com/yldm-ai/kaji/packages/relay"
)

// directHTTPClient stays with the server it was asked for, since the password follows on the same connection.
var directHTTPClient = &http.Client{Transport: directTransport(), CheckRedirect: SameServerOnly}

func directTransport() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	dial := t.DialContext
	t.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		conn, err := dial(ctx, network, addr)
		if err == nil {
			relay.KeepReadBuffer(conn)
		}
		return conn, err
	}
	return t
}

// directDialOptions are for an address that needs no tunnel.
func directDialOptions() *websocket.DialOptions {
	return &websocket.DialOptions{HTTPClient: directHTTPClient}
}
