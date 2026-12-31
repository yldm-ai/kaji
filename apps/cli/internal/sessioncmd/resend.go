//go:build !js

package sessioncmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	daemonRedial = time.Second
	// steadyConnection is how long a connection has to last before the next one that ends counts as a new outage.
	steadyConnection = 30 * time.Second
)

// runConn is the connection of a command that outlives the daemon it began with: every update replaces the daemon, and its sessions go on in the next one. The requests of a run carry its key, so that they can be sent again when the daemon is replaced before it answers.
type runConn struct {
	*client.Client
	key   string
	watch *sessionWatch
	// more, when set, adds handlers to those of the watch.
	more func(*client.EventHandlers)
}

// dial connects to the daemon that the global flags name, in place of the current connection. Events of the old connection, and its end, are forgotten.
func (c *runConn) dial(ctx context.Context) error {
	watch := newSessionWatch()
	handlers := watch.handlers()
	if c.more != nil {
		c.more(&handlers)
	}
	ctx, cancel := context.WithTimeout(ctx, cmdutil.RequestTimeout)
	defer cancel()
	cl, err := cmdutil.DialClient(ctx, handlers)
	if err != nil {
		return err
	}
	c.close()
	c.Client, c.watch = cl, watch
	return nil
}

func (c *runConn) close() {
	if c.Client != nil {
		_ = c.Client.Close()
	}
}

// resend runs fn, and again over a new connection each time the connection ends before the answer. fn may only send requests that carry the key.
func (c *runConn) resend(ctx context.Context, fn func() error) error {
	for {
		err := fn()
		if !errors.Is(err, client.ErrConnectionLost) || ctx.Err() != nil {
			return err
		}
		fmt.Fprintln(os.Stderr, "The daemon went away, perhaps for an update. Waiting for it to come back; the run goes on from there.")
		if err := c.redial(ctx); err != nil {
			return err
		}
	}
}

// goneError ends a command whose daemon went away for good, in words for people. It still counts as client.ErrConnectionLost.
type goneError struct {
	msg   string
	cause error
}

func (e *goneError) Error() string   { return e.msg }
func (e *goneError) Unwrap() []error { return []error{client.ErrConnectionLost, e.cause} }

// goOn runs follow, and again over a new connection each time the connection ends under it. follow is told whether it goes on after such a gap, in which it heard of nothing. With a deadline it does not wait longer than that for the daemon.
func (c *runConn) goOn(ctx context.Context, deadline time.Time, follow func(again bool) error) error {
	var goneSince time.Time
	for again := false; ; again = true {
		began := time.Now()
		err := follow(again)
		// With an answer it does not matter whether the connection has ended since.
		if err == nil || ctx.Err() != nil || !waitBroke(c.Client, err) {
			return err
		}
		if goneSince.IsZero() || time.Since(began) >= steadyConnection {
			goneSince = time.Now()
		} else if time.Since(goneSince) >= cmdutil.DaemonReturn || !deadline.IsZero() && !time.Now().Before(deadline) {
			return &goneError{fmt.Sprintf("the connection to the daemon keeps ending; check it with kaji daemon status%s", cmdutil.OnArg()), err}
		}
		fmt.Fprintln(os.Stderr, "The daemon went away, perhaps for an update. Waiting for it to come back; the session goes on.")
		if err := c.comeBack(ctx, deadline); ctx.Err() != nil {
			return ctx.Err()
		} else if err != nil {
			return &goneError{err.Error(), err}
		}
	}
}

// redial is comeBack for a run, which can be continued by its key.
func (c *runConn) redial(ctx context.Context) error {
	err := c.comeBack(ctx, time.Time{})
	if err != nil && ctx.Err() == nil {
		err = fmt.Errorf("%w\nRun the same command with --idempotency-key %s to continue this run instead of starting another one", err, c.key)
	}
	return err
}

// comeBack connects again once the daemon is there again. It gives up after DaemonReturn, or at the deadline when there is one before that.
func (c *runConn) comeBack(ctx context.Context, deadline time.Time) error {
	wait := cmdutil.DaemonReturn
	if !deadline.IsZero() {
		wait = min(wait, max(time.Until(deadline), 0))
	}
	deadline = time.Now().Add(wait)
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(daemonRedial):
		}
		err := c.dial(ctx)
		if err == nil {
			return nil
		}
		if errors.As(err, new(*protocol.ProtocolMismatchError)) {
			return err
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the daemon did not come back within %s: %w", wait.Round(time.Second), err)
		}
	}
}
