//go:build !js && !ios && !android

package rollout

import (
	"context"
	"fmt"
	"time"
)

// RenewAfter is how long a watch stays on its build before it looks for a newer one. Each renewal is a moment in which something can go wrong, so that not every rollout is one.
const RenewAfter = 6 * time.Hour

// Renewal lets a watch go on in the newer build of this program that it rolled out, which a process that runs for weeks would otherwise never get. Whatever fails leaves the watch as it was, and that build is not tried again.
//
// Note: why the process is replaced from within: see .agents/notes/implemented/process/2027-01-01-a-watch-goes-on-in-the-newer-build.md.
type Renewal struct {
	// Newer returns the program of the newer build, "" while there is none.
	Newer func() string
	// Rehearse starts that build the way Replace does, up to where the watch would begin.
	Rehearse func(ctx context.Context, binary string) error
	// Replace replaces this process by binary. It returns only an error.
	Replace func(binary string) error
	// Desktop builds the clients beside the watch. It may be nil.
	Desktop *DesktopRunner
	Log     func(format string, args ...any)

	// passed is the build whose rehearsal passed, and refused has those that did not take over.
	passed  string
	refused map[string]bool
}

// look replaces this process when there is a newer build, the watch is old enough and nothing runs beside it. Otherwise it returns, with an error when a build was refused. started is when the watch began.
func (n *Renewal) look(ctx context.Context, started time.Time) error {
	if n == nil || ctx.Err() != nil || time.Since(started) < RenewAfter {
		return nil
	}
	binary := n.Newer()
	if binary == "" || n.refused[binary] {
		n.passed = ""
		n.hold(false)
		return nil
	}
	if binary != n.passed {
		if err := n.Rehearse(ctx, binary); err != nil {
			return n.refuse(ctx, binary, err)
		}
		n.passed = binary
		n.Log("this watch goes on in the newer build %s as soon as nothing runs beside it", binary)
	}
	// The locks go with the process. They are not released before, because the watch goes on when this fails.
	if !n.hold(true) || ctx.Err() != nil {
		return nil
	}
	return n.refuse(ctx, binary, n.Replace(binary))
}

// hold keeps the clients from being built, or lets it go on, and reports whether nothing is under way.
func (n *Renewal) hold(held bool) bool { return n.Desktop == nil || n.Desktop.Hold(held) }

// refuse stays on the build that runs. An end of the watch says nothing about the other one.
func (n *Renewal) refuse(ctx context.Context, binary string, err error) error {
	n.passed = ""
	n.hold(false)
	if ctx.Err() != nil {
		return nil
	}
	if n.refused == nil {
		n.refused = map[string]bool{}
	}
	n.refused[binary] = true
	return fmt.Errorf("the watch does not go on in the newer build %s: %w", binary, err)
}
