//go:build !js

package server

import (
	"context"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
	"golang.org/x/sync/errgroup"
)

// checkoutReads bounds how many workspaces are read at once.
const checkoutReads = 8

// checkoutForgeWait is how long all lookups on the forge for one list may take together. A client waits 15 seconds for the list, and the pull requests that are missing follow with the next poll.
const checkoutForgeWait = 5 * time.Second

// readCheckouts fills in the checkout status of every workspace of list. One that changed since the watcher read it runs git several times and may ask the forge for a pull request, so workspaces read one after another would outlast the time a client gives the list.
func (d *Daemon) readCheckouts(ctx context.Context, list []protocol.Workspace) {
	forge, cancel := context.WithTimeout(ctx, checkoutForgeWait)
	defer cancel()
	var g errgroup.Group
	g.SetLimit(checkoutReads)
	for i := range list {
		g.Go(func() error {
			var err error
			st, unchanged := d.watcher.Unchanged(list[i].Cwd, list[i].BaseBranch)
			if unchanged {
				st.Cwd = list[i].Cwd
				st, err = d.git.RenewStatus(ctx, forge, st)
			} else {
				st, err = d.git.WatchStatus(ctx, forge, list[i].Cwd, list[i].BaseBranch)
			}
			if err == nil {
				list[i].CheckoutStatus = &st
			}
			return nil
		})
	}
	_ = g.Wait()
}
