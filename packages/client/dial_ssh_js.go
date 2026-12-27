//go:build js

package client

import (
	"context"
	"errors"

	"github.com/coder/websocket"
)

// sshDialOptions has no ssh client to run in a browser.
func sshDialOptions(context.Context, string) (string, *websocket.DialOptions, error) {
	return "", nil, errors.New("ssh:// hosts need the desktop app or the CLI")
}

func sshDialError(_ string, err error) error { return err }
