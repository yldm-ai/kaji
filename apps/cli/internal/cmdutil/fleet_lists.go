//go:build !js

package cmdutil

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// RequestHost is the connected host that an open request waits on, empty for the daemon itself.
type RequestHost struct {
	HostID   string `json:"hostId,omitempty"`
	HostName string `json:"hostName,omitempty"`
}

// EachAskingHost calls fn with the sessions of the daemon that cl reaches and, when that is the control center and --on names no host, with those of each connected host that has a request open. So a list made from them has what the control digest counts as needsInput.
func EachAskingHost(ctx context.Context, cl *client.Client, fn func(RequestHost, []protocol.SessionSnapshot)) error {
	own, err := cl.ListSessions(ctx, "", true)
	if err != nil {
		return err
	}
	fn(RequestHost{}, own)
	if FlagOn != "" {
		return nil
	}
	st, err := cl.ControlStatus(ctx)
	if errors.Is(err, context.DeadlineExceeded) {
		fmt.Fprintln(os.Stderr, "The connected hosts are missing here: the daemon did not say in time which of them wait.")
	}
	if err != nil {
		// Any other daemon than the control center has only its own sessions to list.
		return nil
	}
	seen := map[string]bool{"": true}
	for _, w := range st.NeedsInput {
		if seen[w.HostID] {
			continue
		}
		seen[w.HostID] = true
		sessions, err := sessionsOn(ctx, cl, w.HostID)
		if err != nil {
			fmt.Fprintf(os.Stderr, "The requests on %s are missing here: %v\n", w.HostName, err)
			continue
		}
		fn(RequestHost{w.HostID, w.HostName}, sessions)
	}
	return nil
}

func sessionsOn(ctx context.Context, via *client.Client, hostID string) ([]protocol.SessionSnapshot, error) {
	cl, err := dialTarget(ctx, client.Options{ClientType: protocol.ClientCLI, Dialer: client.RouteDialer(via, hostID)}, client.EventHandlers{})
	if err != nil {
		return nil, err
	}
	defer cl.Close()
	return cl.ListSessions(ctx, "", true)
}
