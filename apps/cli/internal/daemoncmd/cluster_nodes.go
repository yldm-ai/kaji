//go:build !js

package daemoncmd

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// drainPoll is how often kaji cluster drain looks what still runs.
const drainPoll = 2 * time.Second

// newClusterNodeCmds change what a host of the fleet is for. Each names the host first, like kubectl.
func newClusterNodeCmds() []*cobra.Command {
	yes, no := true, false
	var off bool
	standby := &cobra.Command{
		Use:   "standby <host>",
		Short: "Have a host take over when the control computer is gone",
		Long:  "Have a host take over as the control computer when that is gone for 3 minutes, more than half of the fleet has lost it, and no other computer still reaches it. It takes a fleet of at least three. The webhook, node credentials, cloud pools and `kaji rollout watch` are settings of one computer, so set them up on the standby too.",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			on := !off
			return changeNode(args[0], protocol.PlacementChange{Standby: &on})
		},
	}
	standby.Flags().BoolVar(&off, "off", false, "Stop being a standby")
	return []*cobra.Command{
		{
			Use:   "cordon <host>",
			Short: "Place no new work on a host; what runs there goes on",
			Args:  cobra.ExactArgs(1),
			RunE: func(_ *cobra.Command, args []string) error {
				return changeNode(args[0], protocol.PlacementChange{Cordon: &yes})
			},
		},
		{
			Use:   "uncordon <host>",
			Short: "Place new work on a host again",
			Long:  "Place new work on a host again. A host with the role control stays closed: change that with kaji cluster role.",
			Args:  cobra.ExactArgs(1),
			RunE: func(_ *cobra.Command, args []string) error {
				return changeNode(args[0], protocol.PlacementChange{Cordon: &no})
			},
		},
		{
			Use:     "role <host> <control|worker|any>",
			Short:   "Say whether a host is for control, for work, or for both",
			Long:    "Say what a host is for. control keeps all placed work off it, whatever the work tolerates. worker keeps it from becoming the control computer. any is both, the default. The role does not move the control computer: that is kaji control promote.",
			Example: "  kaji cluster role server control",
			Args:    cobra.ExactArgs(2),
			RunE: func(_ *cobra.Command, args []string) error {
				role := args[1]
				if role == "any" {
					role = ""
				} else if role == "" {
					return errors.New("the role is control, worker or any")
				}
				return changeNode(args[0], protocol.PlacementChange{Role: &role})
			},
		},
		{
			Use:     "label <host> <key=value|key->...",
			Short:   "Add labels to a host, or remove them with key-",
			Example: "  kaji cluster label gpu-box gpu=yes zone-",
			Args:    cobra.MinimumNArgs(2),
			RunE: func(_ *cobra.Command, args []string) error {
				set, remove := splitRemovals(args[1:])
				labels, err := protocol.ParseHostLabels(strings.Join(set, ","))
				if err != nil {
					return err
				}
				return changeNode(args[0], protocol.PlacementChange{SetLabels: labels, RemoveLabels: remove})
			},
		},
		{
			Use:     "taint <host> <key|key=value|key->...",
			Short:   "Add taints to a host, or remove them with key-",
			Example: "  kaji cluster taint gpu-box ci team=web slow-",
			Args:    cobra.MinimumNArgs(2),
			RunE: func(_ *cobra.Command, args []string) error {
				set, remove := splitRemovals(args[1:])
				taints, err := protocol.ParseHostTaints(strings.Join(set, ","))
				if err != nil {
					return err
				}
				return changeNode(args[0], protocol.PlacementChange{AddTaints: taints, RemoveTaints: remove})
			},
		},
		standby,
		newClusterDrainCmd(),
	}
}

// splitRemovals separates the arguments that end in "-", which remove.
func splitRemovals(args []string) (set, remove []string) {
	for _, a := range args {
		if key, ok := strings.CutSuffix(a, "-"); ok {
			remove = append(remove, key)
		} else {
			set = append(set, a)
		}
	}
	return set, remove
}

// findNode returns the host of the fleet that ref names by its ID, its serverId, or its name in kaji host ls or kaji cluster load. The two names differ for the control computer, which reports what it calls itself.
func findNode(hosts []protocol.PlacementHost, saved []protocol.ConnectedHost, ref string) (protocol.PlacementHost, error) {
	names := map[string]string{}
	for _, s := range saved {
		names[s.ID] = s.Name
	}
	var found []protocol.PlacementHost
	var known []string
	for _, h := range hosts {
		if h.ServerID == ref || h.ID != "" && h.ID == ref {
			return h, nil
		}
		own := names[h.ID]
		if strings.EqualFold(h.Name, ref) || own != "" && strings.EqualFold(own, ref) {
			found = append(found, h)
		}
		known = append(known, cmp.Or(own, h.Name, h.ID))
	}
	switch len(found) {
	case 1:
		found[0].Name = cmp.Or(names[found[0].ID], found[0].Name)
		return found[0], nil
	case 0:
		return protocol.PlacementHost{}, fmt.Errorf("no host is called %q; there are %s", ref, strings.Join(known, ", "))
	}
	return protocol.PlacementHost{}, fmt.Errorf("%d hosts are called %q; use the ID that kaji cluster load shows, or the serverId", len(found), ref)
}

// onNode calls fn with a client of the host ref names, which via reaches.
func onNode(ctx context.Context, via *client.Client, ref string, fn func(node *client.Client, h protocol.PlacementHost) error) error {
	st, err := via.PlacementStatus(ctx)
	if err != nil {
		return err
	}
	saved, err := via.ListHubHosts(ctx)
	if err != nil {
		return err
	}
	h, err := findNode(st.Hosts, saved, ref)
	if err != nil {
		return err
	}
	node := via
	if h.ID != "" {
		node = client.New(client.Options{ClientType: protocol.ClientCLI, Dialer: client.RouteDialer(via, h.ID)}, client.EventHandlers{})
		if err := node.Connect(ctx); err != nil {
			return fmt.Errorf("%s cannot be reached: %w", h.Name, err)
		}
		defer node.Close()
	}
	if !node.ServerInfo().Features.HostRoles {
		return fmt.Errorf("the daemon %s on %s is too old for this; update it first", node.ServerInfo().Version, h.Name)
	}
	return fn(node, h)
}

func changeNode(ref string, change protocol.PlacementChange) error {
	return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
		return onNode(ctx, cl, ref, func(node *client.Client, h protocol.PlacementHost) error {
			c, err := node.ChangePlacement(ctx, change)
			if err != nil {
				return err
			}
			cmdutil.PrintOutput(c, func() { fmt.Println(describeNode(h.Name, c)) })
			return nil
		})
	})
}

// describeNode says in one line what a host is for.
func describeNode(name string, c protocol.PlacementConfig) string {
	state := "takes placed work"
	switch {
	case c.Role == protocol.HostRoleControl:
		state = "is a control host and takes no placed work"
	case c.Disabled:
		state = "is cordoned and takes no placed work"
	}
	parts := []string{name + " " + state, "role " + cmp.Or(c.Role, "any")}
	if c.Disabled && c.Role == protocol.HostRoleControl {
		parts = append(parts, "cordoned")
	}
	if c.Standby {
		parts = append(parts, "standby for the control computer")
	}
	if len(c.Labels) > 0 {
		parts = append(parts, "labels "+protocol.FormatHostLabels(c.Labels))
	}
	if len(c.Taints) > 0 {
		parts = append(parts, "taints "+strings.Join(c.Taints, ","))
	}
	return strings.Join(parts, "; ")
}

// drainResult is what kaji cluster drain leaves behind.
type drainResult struct {
	Host  string         `json:"host"`
	Moved []drainSession `json:"moved,omitempty"`
	// Stayed are the idle sessions that could not move.
	Stayed []drainSession `json:"stayed,omitempty"`
}

type drainSession struct {
	SessionID string `json:"sessionId"`
	Title     string `json:"title,omitempty"`
	// Host is where it moved, and Reason why it stayed.
	Host   string `json:"host,omitempty"`
	Reason string `json:"reason,omitempty"`
}

func newClusterDrainCmd() *cobra.Command {
	var move bool
	var timeout time.Duration
	cmd := &cobra.Command{
		Use:   "drain <host>",
		Short: "Cordon a host and wait until nothing runs there",
		Long:  "Cordon a host and wait until no session runs there. Nothing is stopped: sessions finish by themselves. With --move, idle sessions continue on other hosts that take work, in a new worktree with their changes; the ones that cannot move are listed and stay. The host stays cordoned afterwards, also when the wait times out or is interrupted: kaji cluster uncordon ends that.",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			ctx, stop := cmdutil.SignalContext()
			defer stop()
			if timeout > 0 {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, timeout)
				defer cancel()
			}
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			return onNode(ctx, cl, args[0], func(node *client.Client, h protocol.PlacementHost) error {
				yes := true
				if _, err := node.ChangePlacement(ctx, protocol.PlacementChange{Cordon: &yes}); err != nil {
					return err
				}
				res, err := drainNode(ctx, cl, node, h, move)
				if err != nil {
					return fmt.Errorf("%s is cordoned but not drained: %w", h.Name, err)
				}
				cmdutil.PrintOutput(res, func() {
					for _, s := range res.Moved {
						fmt.Printf("Moved %s (%s) to %s\n", s.SessionID, s.Title, s.Host)
					}
					for _, s := range res.Stayed {
						fmt.Printf("Stayed: %s (%s): %s\n", s.SessionID, s.Title, s.Reason)
					}
					fmt.Printf("Nothing runs on %s any more. It stays cordoned until kaji cluster uncordon.\n", h.Name)
				})
				return nil
			})
		},
	}
	cmd.Flags().BoolVar(&move, "move", false, "Continue idle sessions on other hosts")
	cmd.Flags().DurationVar(&timeout, "timeout", 0, "Give up after this long, such as 30m (default: wait as long as it takes)")
	return cmd
}

// drainNode waits until no session of node runs, and with move continues the idle ones elsewhere.
func drainNode(ctx context.Context, via, node *client.Client, h protocol.PlacementHost, move bool) (drainResult, error) {
	res := drainResult{Host: h.Name}
	tried := map[string]bool{}
	said := ""
	for {
		sessions, err := node.ListSessions(ctx, "", false)
		if err != nil {
			return res, err
		}
		var busy []string
		for _, s := range sessions {
			if sessionBusy(s) {
				busy = append(busy, cmp.Or(s.Title, s.ID))
				continue
			}
			if _, _, _, moved := protocol.SessionMovedTo(s); !move || moved || tried[s.ID] {
				continue
			}
			tried[s.ID] = true
			out := drainSession{SessionID: s.ID, Title: s.Title}
			if out.Host, err = moveAway(ctx, via, node, h, s.ID); err == nil {
				res.Moved = append(res.Moved, out)
			} else if ctx.Err() != nil {
				return res, ctx.Err()
			} else {
				out.Reason = err.Error()
				res.Stayed = append(res.Stayed, out)
			}
		}
		if len(busy) == 0 {
			return res, nil
		}
		if msg := fmt.Sprintf("Waiting for %d running on %s: %s", len(busy), h.Name, strings.Join(busy, ", ")); msg != said {
			said = msg
			fmt.Fprintln(os.Stderr, msg)
		}
		select {
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return res, fmt.Errorf("the time is over, and these still run: %s", strings.Join(busy, ", "))
			}
			return res, ctx.Err()
		case <-time.After(drainPoll):
		}
	}
}

// sessionBusy reports whether s is at work or goes on by itself.
func sessionBusy(s protocol.SessionSnapshot) bool {
	return s.Status == protocol.SessionStatusRunning || s.Status == protocol.SessionStatusInitializing || len(s.QueuedMessages) > 0 || s.WaitingOn != nil
}

// moveTargets lists the hosts that may take an idle session from a drained one, the least loaded one first. It takes no slot while it is idle, so a host that is only busy may have it.
func moveTargets(hosts []protocol.PlacementHost, from string) []protocol.PlacementHost {
	hosts = slices.DeleteFunc(slices.Clone(hosts), func(h protocol.PlacementHost) bool {
		switch h.Reason {
		case "", protocol.PlacementNoSlot, protocol.PlacementCPU, protocol.PlacementSessions:
			return h.ServerID == from || h.Load == nil
		}
		return true
	})
	slices.SortStableFunc(hosts, func(a, b protocol.PlacementHost) int { return cmp.Compare(a.Load.Score, b.Load.Score) })
	return hosts
}

// moveAway continues an idle session on the first other host that can take it, and returns its name.
func moveAway(ctx context.Context, via, node *client.Client, from protocol.PlacementHost, sessionID string) (string, error) {
	var hosts []protocol.PlacementHost
	// The control computer reads the hosts every few seconds, so one that was just opened may still look closed.
	for i := 0; ; i++ {
		st, err := via.PlacementStatus(ctx)
		if err != nil {
			return "", err
		}
		if hosts = moveTargets(st.Hosts, from.ServerID); len(hosts) > 0 || i == 3 {
			break
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(drainPoll):
		}
	}
	why := errors.New("no other host takes new work")
	for _, h := range hosts {
		req := protocol.SessionMoveRequest{SessionID: sessionID, HostID: h.ServerID, Mode: protocol.SessionMoveModeMove, AddProject: true}
		est, err := node.EstimateSessionMove(ctx, req)
		if err == nil && est.Blocked(true) {
			var codes []string
			for _, b := range est.Blockers {
				codes = append(codes, strings.TrimSpace(b.Code+" "+b.Detail))
			}
			err = errors.New(strings.Join(codes, "; "))
		}
		if err == nil {
			err = runMove(ctx, node, req)
		}
		if err == nil {
			return h.Name, nil
		}
		why = fmt.Errorf("%s: %w", h.Name, err)
	}
	return "", why
}

func runMove(ctx context.Context, node *client.Client, req protocol.SessionMoveRequest) error {
	job, err := node.StartSessionMove(ctx, req)
	for err == nil && !job.Finished() {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
		var all []protocol.SessionMoveSnapshot
		if all, err = node.ListSessionMoves(ctx); err != nil {
			return err
		}
		i := slices.IndexFunc(all, func(m protocol.SessionMoveSnapshot) bool { return m.ID == job.ID })
		if i < 0 {
			return errors.New("the move is not known any more")
		}
		job = all[i]
	}
	if err == nil && job.Phase != protocol.SessionMoveDone {
		err = errors.New(cmp.Or(job.Error, job.Phase))
	}
	return err
}
