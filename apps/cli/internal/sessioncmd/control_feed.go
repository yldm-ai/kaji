//go:build !js

package sessioncmd

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"path/filepath"

	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/automation/eventhooks"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// openFeed follows the events of the control computer through the daemon that the flags choose, with the follower that open makes. note is told of each answer. The returned function ends it.
func openFeed(ctx context.Context, note func(protocol.ControlEventsResponse, error), open func(*eventhooks.Feed) (*eventhooks.Follower, error)) (*eventhooks.Follower, func(), error) {
	var cl *client.Client
	var lost <-chan error
	drop := func() {
		if cl != nil {
			_ = cl.Close()
			cl = nil
		}
	}
	feed := &eventhooks.Feed{Note: note}
	feed.Ask = func(ctx context.Context, req protocol.ControlEventsRequest) (protocol.ControlEventsResponse, error) {
		if cl == nil {
			var onDisconnect func(error)
			var err error
			lost, onDisconnect = cmdutil.ConnectionLost()
			if cl, err = cmdutil.DialClient(ctx, client.EventHandlers{OnDisconnect: onDisconnect}); err != nil {
				cl = nil
				return protocol.ControlEventsResponse{}, err
			}
		}
		// The daemon waits for the control computer, and answers itself when that one froze.
		actx, cancel := context.WithTimeout(ctx, protocol.ControlEventsWait+cmdutil.RequestTimeout)
		defer cancel()
		res, err := cl.ControlEvents(actx, req)
		select {
		case <-lost:
			drop()
		default:
			if actx.Err() != nil {
				drop()
			}
		}
		return res, err
	}
	f, err := open(feed)
	if err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		feed.Run(ctx)
		drop()
	}()
	return f, func() { cancel(); <-done; f.Close() }, nil
}

// noteFeed says on log which computer the events come from, when that changes, and once why they do not come.
func noteFeed(log io.Writer) func(protocol.ControlEventsResponse, error) {
	from, failed := "", ""
	return func(res protocol.ControlEventsResponse, err error) {
		if err != nil {
			why := err.Error()
			if protocol.IsUnsupportedRPCError(err) {
				why = "this daemon or the control computer runs an older Kaji without this; update it"
			}
			if why != failed {
				failed = why
				_, _ = fmt.Fprintf(log, "No events at the moment, trying again: %s\n", cmdutil.OneLine(why, 1000))
			}
			return
		}
		if from != res.ServerID || failed != "" {
			from, failed = res.ServerID, ""
			_, _ = fmt.Fprintf(log, "Reading the events of the control computer %s\n", cmdutil.PlainText(cmp.Or(res.Name, res.ServerID)))
		}
		if res.Missed {
			_, _ = fmt.Fprintln(log, "Some events are too old to be kept there; `kaji control status` has the current state")
		}
	}
}

// feedCursor is the cursor of a reader that names none.
func feedCursor() (string, error) {
	home, err := config.ResolveHomeDir(cmdutil.FlagHome)
	return filepath.Join(home, "control-follow.cursor"), err
}
