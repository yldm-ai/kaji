//go:build !js

package automationcmd

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// NewLockCmd takes, renews, gives up and lists the locks with which sessions take turns on a project repository, a test device, or another shared resource.
func NewLockCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "lock", Short: "Let sessions take turns on a project repository, a test device or another shared resource"}
	cmd.AddCommand(newLockLsCmd(), newLockAcquireCmd(), newLockRenewCmd(), newLockReleaseCmd())
	return cmd
}

// lockRequest names the device, resource, or repository of --cwd or the current folder.
func lockRequest(args []string, device, deviceHost, cwd string) (protocol.SessionLockRequest, error) {
	if strings.TrimSpace(device) != "" {
		if len(args) > 0 {
			return protocol.SessionLockRequest{}, errors.New("pass either a positional resource name or --device, not both")
		}
		return protocol.SessionLockRequest{Device: strings.TrimSpace(device), DeviceHost: strings.TrimSpace(deviceHost)}, nil
	}
	if len(args) > 0 {
		if strings.TrimSpace(args[0]) == "" {
			return protocol.SessionLockRequest{}, errors.New("the resource name is empty")
		}
		return protocol.SessionLockRequest{Resource: args[0], DeviceHost: strings.TrimSpace(deviceHost)}, nil
	}
	dir, err := cmdutil.WorkingDir(cwd)
	return protocol.SessionLockRequest{Cwd: dir}, err
}

func lockSessionLabel(c protocol.SessionLockClaim) string {
	label := c.SessionID
	if c.Title != "" {
		label = fmt.Sprintf("%s (%s)", c.Title, c.SessionID)
	}
	if host := c.ServerName; host != "" {
		return label + "@" + host
	}
	if c.ServerID != "" {
		return label + "@" + c.ServerID
	}
	return label
}

func lockExpiryLabel(c protocol.SessionLockClaim) string {
	if c.ExpiresAt == nil {
		return "-"
	}
	rem := time.Until(*c.ExpiresAt).Round(time.Second)
	if rem <= 0 {
		return "expired"
	}
	return rem.String()
}

func newLockLsCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "ls",
		Short: "List held locks and the sessions waiting for them",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				list, err := cl.ListSessionLocks(ctx)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(list, func() {
					rows := make([][]string, len(list))
					for i, l := range list {
						waiting := make([]string, len(l.Queue))
						for j, c := range l.Queue {
							waiting[j] = lockSessionLabel(c)
						}
						kind := l.Kind
						if kind == "" {
							kind = protocol.SessionLockKindResource
							if l.Repo != "" {
								kind = protocol.SessionLockKindProject
							}
						}
						name := l.Name
						if l.DeviceHost != "" {
							name = l.Name + " (" + l.DeviceHost + ")"
						}
						rows[i] = []string{
							kind,
							name,
							lockSessionLabel(l.Holder),
							time.Since(l.Holder.Since).Round(time.Second).String(),
							lockExpiryLabel(l.Holder),
							cmdutil.OrDash(l.Holder.Reason),
							cmdutil.OrDash(strings.Join(waiting, ", ")),
						}
					}
					cmdutil.PrintTable([]string{"KIND", "LOCK", "HOLDER", "HELD FOR", "EXPIRES", "REASON", "WAITING"}, rows)
				})
				return nil
			})
		},
	}
}

func newLockAcquireCmd() *cobra.Command {
	var sessionID, device, deviceHost, cwd, reason string
	var noWait bool
	var ttlSeconds int
	cmd := &cobra.Command{
		Use:   "acquire [resource]",
		Short: "Take a lock for a session, or join its queue",
		Long:  "Take the lock on a named resource, a test device (--device), or the repository of the current folder, for the calling session. The command never blocks. When another session holds the lock it joins the queue and fails, so that a command chained after it does not run without the lock; the session gets a message once the lock is its own.",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			req, err := lockRequest(args, device, deviceHost, cwd)
			if err != nil {
				return err
			}
			if req.SessionID, err = heartbeatSessionID(sessionID); err != nil {
				return err
			}
			req.Reason, req.NoWait, req.TTLSeconds = reason, noWait, ttlSeconds
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				res, err := cl.AcquireSessionLock(ctx, req)
				if err != nil {
					return err
				}
				var held []string
				if res.Acquired {
					held = []string{res.Lock.Name}
				}
				cmdutil.PrintOutputIDs(res, held, func() { fmt.Println(res.Guidance) })
				if res.Acquired {
					return nil
				}
				if res.Position > 0 {
					return fmt.Errorf("%s is held by %s; number %d in the queue", res.Lock.Name, lockSessionLabel(res.Lock.Holder), res.Position)
				}
				return fmt.Errorf("%s is held by %s", res.Lock.Name, lockSessionLabel(res.Lock.Holder))
			})
		},
	}
	cmdutil.SessionFlag(cmd, &sessionID, "Session that takes the lock (default: $KAJI_SESSION_ID)")
	cmd.Flags().StringVar(&device, "device", "", "Test device, emulator, or simulator to lock exclusively")
	cmd.Flags().StringVar(&deviceHost, "device-host", "", "Host name or server ID owning --device (default: this host)")
	cmd.Flags().StringVar(&cwd, "cwd", "", "Folder in the repository to lock (default: the current folder)")
	cmd.Flags().StringVar(&reason, "reason", "", "What the lock is needed for")
	cmd.Flags().BoolVar(&noWait, "no-wait", false, "Do not join the queue when another session holds the lock")
	cmd.Flags().IntVar(&ttlSeconds, "ttl", 0, "Optional lease duration in seconds")
	return cmd
}

func newLockRenewCmd() *cobra.Command {
	var sessionID, device, deviceHost, cwd, reason string
	var ttlSeconds int
	cmd := &cobra.Command{
		Use:   "renew [resource]",
		Short: "Extend the lease of a lock you hold",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			req, err := lockRequest(args, device, deviceHost, cwd)
			if err != nil {
				return err
			}
			if req.SessionID, err = heartbeatSessionID(sessionID); err != nil {
				return err
			}
			req.Reason, req.TTLSeconds = reason, ttlSeconds
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				res, err := cl.RenewSessionLock(ctx, req)
				if err != nil {
					return err
				}
				var renewed []string
				if res.Renewed {
					renewed = []string{res.Lock.Name}
				}
				cmdutil.PrintOutputIDs(res, renewed, func() {
					switch {
					case !res.Renewed:
						fmt.Printf("You do not hold the lock on %s\n", res.Lock.Name)
					case res.Lock.Holder.ExpiresAt == nil:
						fmt.Printf("Renewed %s\n", res.Lock.Name)
					default:
						fmt.Printf("Renewed %s (expires in %s)\n", res.Lock.Name, lockExpiryLabel(res.Lock.Holder))
					}
				})
				if !res.Renewed {
					return fmt.Errorf("you do not hold the lock on %s", res.Lock.Name)
				}
				return nil
			})
		},
	}
	cmdutil.SessionFlag(cmd, &sessionID, "Session that holds the lock (default: $KAJI_SESSION_ID)")
	cmd.Flags().StringVar(&device, "device", "", "Test device, emulator, or simulator to renew")
	cmd.Flags().StringVar(&deviceHost, "device-host", "", "Host name or server ID owning --device (default: this host)")
	cmd.Flags().StringVar(&cwd, "cwd", "", "Folder in the repository (default: the current folder)")
	cmd.Flags().StringVar(&reason, "reason", "", "Updated reason for holding the lock")
	cmd.Flags().IntVar(&ttlSeconds, "ttl", 0, "New lease duration in seconds")
	return cmd
}

func newLockReleaseCmd() *cobra.Command {
	var sessionID, device, deviceHost, cwd string
	var force bool
	cmd := &cobra.Command{
		Use:   "release [resource]",
		Short: "Give up a session's lock or its place in the queue",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			req, err := lockRequest(args, device, deviceHost, cwd)
			if err != nil {
				return err
			}
			if !force {
				if req.SessionID, err = heartbeatSessionID(sessionID); err != nil {
					return fmt.Errorf("%w; --force takes the lock from whoever holds it", err)
				}
			}
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				res, err := cl.ReleaseSessionLock(ctx, req)
				if err != nil {
					return err
				}
				var released []string
				if res.Released {
					released = []string{res.Name}
				}
				cmdutil.PrintOutputIDs(res, released, func() {
					switch {
					case !res.Released:
						fmt.Printf("There was no lock on %s to release\n", res.Name)
					case res.Next != nil:
						fmt.Printf("Released; %s is held by %s\n", res.Name, lockSessionLabel(*res.Next))
					default:
						fmt.Printf("Released %s\n", res.Name)
					}
				})
				return nil
			})
		},
	}
	cmdutil.SessionFlag(cmd, &sessionID, "Session that gives up the lock (default: $KAJI_SESSION_ID)")
	cmd.Flags().StringVar(&device, "device", "", "Test device, emulator, or simulator to release")
	cmd.Flags().StringVar(&deviceHost, "device-host", "", "Host name or server ID owning --device (default: this host)")
	cmd.Flags().StringVar(&cwd, "cwd", "", "Folder in the repository (default: the current folder)")
	cmd.Flags().BoolVar(&force, "force", false, "Take the lock from whoever holds it and tell that session")
	cmd.MarkFlagsMutuallyExclusive("session", "force")
	return cmd
}
