//go:build darwin && !ios

package uicmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client/uilink"
)

// linkTimeout bounds a question that the app answers from memory.
const linkTimeout = 3 * time.Second

// treeTimeout bounds the walk through the controls of a window, for which the app may be busy.
const treeTimeout = 15 * time.Second

var (
	errOldApp    = errors.New("the running Kaji app is older than this command and cannot do this for it: update the app and start it again")
	errLocked    = errors.New("the screen of this Mac is locked, and macOS lets no program operate windows until it is unlocked; kaji ui windows, tree, wait and screenshot work meanwhile")
	errUntrusted = errors.New("macOS does not let the Kaji app control the computer: turn on Kaji under Accessibility in System Settings > Privacy & Security")
)

// linkDir is uilink.Dir; tests replace it.
var linkDir = uilink.Dir

// link reaches the app pid. A command that the app itself runs may ask it for everything but to run a command.
func link(pid int) (*uilink.Client, error) {
	dir, err := linkDir()
	if err != nil {
		return nil, err
	}
	return uilink.Dial(dir, pid), nil
}

// appWindows asks the apps for their windows and leaves out those that do not answer.
func appWindows(pids []int) map[int][]int {
	ctx, cancel := context.WithTimeout(context.Background(), linkTimeout)
	defer cancel()
	out := map[int][]int{}
	for _, pid := range pids {
		if cl, err := link(pid); err == nil {
			if numbers, err := cl.Windows(ctx); err == nil {
				out[pid] = numbers
			}
		}
	}
	return out
}

// appTree has the app list the controls of its own window, which macOS hides from all other programs while the screen is locked.
func appTree(ctx context.Context, w window, o options) ([]element, error) {
	ctx, cancel := context.WithTimeout(ctx, treeTimeout)
	defer cancel()
	cl, err := link(w.PID)
	if err != nil {
		return nil, err
	}
	all, err := cl.Tree(ctx, w.Window, o.values)
	if errors.Is(err, uilink.ErrNoLink) {
		return nil, fmt.Errorf("the screen of this Mac is locked, so only the app can list its controls: %w", errOldApp)
	}
	out := []element{}
	for _, v := range all {
		if o.matches(v) {
			out = append(out, element{Element: v})
		}
	}
	return out, err
}

// appPicture has the app take a picture of its own window, for which macOS asks no permission.
func appPicture(ctx context.Context, w window) ([]byte, error) {
	cl, err := link(w.PID)
	if err != nil {
		return nil, err
	}
	return cl.Screenshot(ctx, w.Window)
}

// handOver has the app run a command that this program has no Accessibility permission for.
func handOver(w window, op string, args []string, o options) error {
	if os.Getenv(uilink.DirectEnv) != "" {
		return errUntrusted
	}
	cl, err := link(w.PID)
	if err != nil {
		return err
	}
	c := uilink.Command{Window: w.Window, Op: op, Args: args, Flags: o.flags}
	if op == "type" || op == "set" {
		// Other users can read arguments.
		c.Args, c.Stdin, c.Flags = nil, args[0], append(c.Flags, "--stdin")
	}
	res, err := cl.Run(context.Background(), c)
	if errors.Is(err, uilink.ErrNoLink) {
		return errOldApp
	}
	if err != nil {
		return err
	}
	cmdutil.PrintText(res.Stdout)
	if res.Code == 0 {
		_, _ = os.Stderr.WriteString(res.Stderr)
		return nil
	}
	if msg := strings.TrimSpace(res.Stderr); msg != "" {
		return errors.New(msg)
	}
	return errors.New("the Kaji app could not run the command")
}
