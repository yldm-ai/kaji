//go:build !js

package daemoncmd

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	jsonv2 "github.com/go-json-experiment/json"
	jsonv1 "github.com/go-json-experiment/json/v1"
	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// NewClusterCmd shows how work spreads over the hosts.
func NewClusterCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "cluster", Short: "Show the hosts and where new work goes, and change what a host is for"}
	cmd.AddCommand(newClusterLoadCmd())
	cmd.AddCommand(newClusterNodeCmds()...)
	return cmd
}

// newDaemonVersionCmds change the version of a standalone daemon, on this computer or on the one --host names.
func newDaemonVersionCmds() []*cobra.Command {
	var timeout time.Duration
	var yes bool
	action := func(use, short string, run func(ctx context.Context) error) *cobra.Command {
		c := &cobra.Command{Use: use, Short: short, Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, cancel := context.WithTimeout(cmd.Context(), timeout)
			defer cancel()
			return run(ctx)
		}}
		c.Flags().DurationVar(&timeout, "timeout", 10*time.Minute, "How long to wait for the outcome")
		return c
	}
	update := action("update", "Look for a newer release now and install it; sessions, terminals and scripts go on", func(ctx context.Context) error {
		before, err := daemonVersions(ctx)
		if err != nil {
			return err
		}
		return changeVersion(ctx, before, protocol.DaemonUpdate)
	})
	rollback := action("rollback", "Go back to the previous version, and skip the current one in auto-update", func(ctx context.Context) error {
		before, err := daemonVersions(ctx)
		if err != nil {
			return err
		}
		if before.Previous == "" {
			return errors.New("there is no previous version to roll back to")
		}
		if !yes && !cmdutil.Confirm(fmt.Sprintf("Roll back to %s? Auto-update skips the current version then.", before.Previous)) {
			return errors.New("nothing was changed")
		}
		return changeVersion(ctx, before, protocol.DaemonRollBack)
	})
	rollback.Flags().BoolVarP(&yes, "yes", "y", false, "Do not ask for confirmation")
	return []*cobra.Command{update, rollback}
}

func withVersions(ctx context.Context, fn func(cl *client.Client) error) error {
	cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
	if err != nil {
		return fmt.Errorf("daemon unreachable (%w)", err)
	}
	defer cl.Close()
	if !cl.ServerInfo().Features.DaemonVersion {
		return fmt.Errorf("the daemon %s is too old for this; update it first", cl.ServerInfo().Version)
	}
	return fn(cl)
}

func daemonVersions(ctx context.Context) (st protocol.DaemonVersions, err error) {
	err = withVersions(ctx, func(cl *client.Client) error {
		st, err = cl.DaemonVersions(ctx)
		return err
	})
	return st, err
}

// changeVersion starts an action that replaces the daemon and waits for its outcome, across the change.
func changeVersion(ctx context.Context, before protocol.DaemonVersions, action string) error {
	if err := withVersions(ctx, func(cl *client.Client) error { return cl.DaemonVersionAction(ctx, action) }); err != nil {
		return err
	}
	for {
		attempt, cancel := context.WithTimeout(ctx, 5*time.Second)
		st, err := daemonVersions(attempt)
		cancel()
		if err == nil {
			if text, done, err := rolloutOutcome(before, st, action); done {
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(map[string]any{"action": action, "rollout": st.Rollout, "update": st.Update}, func() { fmt.Println(text) })
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return errors.New("the outcome is not known yet; `kaji daemon status` shows it")
		case <-time.After(300 * time.Millisecond):
		}
	}
}

// rolloutOutcome tells how the action started after before ended, once it has.
func rolloutOutcome(before, now protocol.DaemonVersions, action string) (text string, done bool, err error) {
	if r := now.Rollout; r != nil && (before.Rollout == nil || !r.StartedAt.Equal(before.Rollout.StartedAt)) {
		switch r.State {
		case protocol.RolloutDone:
			return fmt.Sprintf("%s took over from %s.", r.To, r.From), true, nil
		case protocol.RolloutWaiting:
			return fmt.Sprintf("%s waits, because the daemon is %s. It rolls in by itself.", r.To, r.Error), true, nil
		case protocol.RolloutFailed:
			return "", true, errors.New(r.Error)
		}
		return "", false, nil
	}
	if action != protocol.DaemonUpdate || now.Update == nil {
		return "", false, nil
	}
	switch now.Update.State {
	case protocol.AutoUpdateCurrent:
		return fmt.Sprintf("%s is the newest release.", now.Update.Latest), true, nil
	case protocol.AutoUpdateError, protocol.AutoUpdateFailed, protocol.AutoUpdatePinned:
		return "", true, errors.New(now.Update.Detail)
	}
	return "", false, nil
}

// versionNotes says in a line each what the last rollout, auto-update and the previous version are.
func versionNotes(st protocol.DaemonVersions) []string {
	var out []string
	if r := st.Rollout; r != nil {
		line := fmt.Sprintf("Rollout:  %s, %s → %s, %s", r.Action, r.From, r.To, r.State)
		if r.Error != "" {
			line += " (" + strings.TrimSpace(r.Error) + ")"
		}
		out = append(out, line)
	}
	if up := st.Update; up != nil {
		line := "Updates:  " + up.State
		if up.State == "" {
			line += "first check soon"
		}
		if up.Latest != "" {
			line += ", newest release " + up.Latest
		}
		if up.Detail != "" {
			line += " (" + strings.TrimSpace(up.Detail) + ")"
		}
		out = append(out, line)
	}
	if st.Previous != "" {
		out = append(out, "Previous: "+st.Previous+" (`kaji daemon rollback`)")
	}
	return out
}

// printVersions shows what a daemon status reply says about the version of the daemon.
func printVersions(rpc any) {
	reply, _ := rpc.(map[string]any)
	data, err := jsonv2.Marshal(reply["versions"], jsonv1.DefaultOptionsV1())
	var st protocol.DaemonVersions
	if err != nil || jsonv2.Unmarshal(data, &st, jsonv1.DefaultOptionsV1()) != nil {
		return
	}
	for _, line := range versionNotes(st) {
		fmt.Println(line)
	}
}
