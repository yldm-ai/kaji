//go:build !js

package daemoncmd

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

// parsePermissionFlags reads --permissions, nil when it was left out, or else --preset.
func parsePermissionFlags(preset string, perms []string) ([]protocol.DaemonPermission, error) {
	if perms != nil {
		out, err := protocol.ParseDaemonPermissions(perms)
		if err == nil && len(out) == 0 {
			// An unset shell variable must not grant what the preset does.
			err = errors.New("--permissions names no permission")
		}
		return out, err
	}
	if preset == "" {
		return nil, nil
	}
	return protocol.PresetPermissions(protocol.AccessPreset(preset))
}

func formatPermissions(perms []protocol.DaemonPermission) string {
	if p := protocol.PresetFor(perms); p != "" {
		return string(p)
	}
	return strings.Join(permissionNames(perms), ",")
}

func permissionNames(perms []protocol.DaemonPermission) []string {
	out := make([]string, len(perms))
	for i, p := range perms {
		out[i] = string(p)
	}
	return out
}

// withDaemon dials the daemon with a short timeout and runs fn.
func withDaemon(fn func(ctx context.Context, cl *client.Client) error) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
	if err != nil {
		return err
	}
	defer cl.Close()
	return fn(ctx, cl)
}

// NewDaemonAccessCmds returns the `kaji daemon clients|invite|invitations|devices|access-log|mcp-client` commands.
func NewDaemonAccessCmds() []*cobra.Command {
	var clientsAll bool
	clientsCmd := &cobra.Command{
		Use:   "clients",
		Short: "List apps and devices connected to the daemon",
		RunE: func(cmd *cobra.Command, args []string) error {
			return withDaemon(func(ctx context.Context, cl *client.Client) error {
				snap, err := cl.ListConnectedClients(ctx, clientsAll, false)
				if err != nil {
					return err
				}
				list := snap.Sessions
				cmdutil.PrintOutput(list, func() {
					for _, c := range list {
						cur := ""
						if c.IsCurrentSession {
							cur = " (this session)"
						}
						who := c.PrincipalID
						if c.PrincipalName != "" {
							who = c.PrincipalName + " (" + c.PrincipalID + ")"
						}
						name := c.Name
						if name == "" {
							name = string(c.ClientType)
						}
						fmt.Printf("%s  %-8s %-9s %-22s %-20s %s  %s  connected %s%s\n", c.SessionID, c.ClientType, c.Transport, c.RemoteAddr, name, who, formatPermissions(c.Permissions), time.Since(c.ConnectedAt).Round(time.Second), cur)
					}
				})
				return nil
			})
		},
	}

	clientsCmd.Flags().BoolVar(&clientsAll, "all", false, "Include CLI and MCP sessions")

	var invPreset, invLabel string
	var invPerms []string
	var invTTL time.Duration
	inviteCmd := &cobra.Command{
		Use:   "invite",
		Short: "Create a single-use pairing invitation with scoped permissions, as a QR code and a link",
		RunE: func(cmd *cobra.Command, args []string) error {
			perms, err := parsePermissionFlags(invPreset, invPerms)
			if err != nil {
				return err
			}
			return withDaemon(func(ctx context.Context, cl *client.Client) error {
				p, err := pairHere(ctx, cl, protocol.CreateInvitationRequest{
					Label:       invLabel,
					Permissions: perms,
					TTLSeconds:  int(invTTL.Seconds()),
				})
				if err != nil {
					return err
				}
				res := p.CreateInvitationResponse
				cmdutil.PrintOutputIDs(res, []string{res.Link}, func() {
					fmt.Printf("Invitation %s (%s), expires %s\n", res.Invitation.ID, formatPermissions(res.Invitation.Permissions), res.Invitation.ExpiresAt.Local().Format(time.RFC3339))
					p.print()
				})
				return nil
			})
		},
	}
	inviteCmd.Flags().StringVar(&invPreset, "preset", string(protocol.PresetOperator), "Permission preset: owner, operator, or viewer")
	inviteCmd.Flags().StringSliceVar(&invPerms, "permissions", nil, "Explicit permissions (overrides --preset), e.g. workspace.read,workspace.write")
	inviteCmd.Flags().StringVar(&invLabel, "label", "", "Name for the device that redeems the invitation")
	inviteCmd.Flags().DurationVar(&invTTL, "ttl", 15*time.Minute, "Invitation lifetime (max 168h)")

	invitationsCmd := &cobra.Command{
		Use:   "invitations",
		Short: "List pending pairing invitations",
		RunE: func(cmd *cobra.Command, args []string) error {
			return withDaemon(func(ctx context.Context, cl *client.Client) error {
				list, err := cl.ListInvitations(ctx)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(list, func() {
					if len(list) == 0 {
						fmt.Println("No pending invitations.")
					}
					for _, inv := range list {
						fmt.Printf("%s  %-16s %-10s expires %s\n", inv.ID, inv.Label, formatPermissions(inv.Permissions), inv.ExpiresAt.Local().Format(time.RFC3339))
					}
				})
				return nil
			})
		},
	}
	invitationsCmd.AddCommand(&cobra.Command{
		Use:   "revoke <invitation-id>",
		Short: "Cancel a pending invitation",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withDaemon(func(ctx context.Context, cl *client.Client) error {
				if err := cl.RevokeInvitation(ctx, args[0]); err != nil {
					return err
				}
				cmdutil.PrintDone("revoked", args[0], "Revoked invitation "+args[0])
				return nil
			})
		},
	})

	devicesCmd := &cobra.Command{
		Use:   "devices",
		Short: "List paired devices and their permissions",
		RunE: func(cmd *cobra.Command, args []string) error {
			return withDaemon(func(ctx context.Context, cl *client.Client) error {
				list, err := cl.ListPrincipals(ctx)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(list, func() {
					if len(list) == 0 {
						fmt.Println("No device is paired; kaji pair connects one.")
						return
					}
					rows := make([][]string, len(list))
					for i, p := range list {
						state := "offline"
						if p.Online {
							state = "online"
						}
						seen := "-"
						if p.LastSeenAt != nil {
							seen = p.LastSeenAt.Local().Format(time.DateTime)
						}
						rows[i] = []string{p.ID, cmdutil.OrDash(p.Name), formatPermissions(p.Permissions), state, p.CreatedAt.Local().Format(time.DateTime), seen}
					}
					cmdutil.PrintTable([]string{"DEVICE ID", "NAME", "MAY", "STATE", "PAIRED", "LAST CONNECTED"}, rows)
				})
				return nil
			})
		},
	}
	devicesCmd.AddCommand(&cobra.Command{
		Use:   "revoke <device-id>",
		Short: "Revoke a paired device and disconnect its sessions",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withDaemon(func(ctx context.Context, cl *client.Client) error {
				if err := cl.RevokePrincipal(ctx, args[0]); err != nil {
					return err
				}
				cmdutil.PrintDone("revoked", args[0], "Revoked device "+args[0])
				return nil
			})
		},
	})
	var setPreset string
	var setPerms []string
	setCmd := &cobra.Command{
		Use:   "set <device-id>",
		Short: "Replace a paired device's permissions",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			perms, err := parsePermissionFlags(setPreset, setPerms)
			if err != nil {
				return err
			}
			if len(perms) == 0 {
				return fmt.Errorf("pass --preset or --permissions")
			}
			return withDaemon(func(ctx context.Context, cl *client.Client) error {
				p, err := cl.UpdatePrincipal(ctx, protocol.UpdatePrincipalRequest{PrincipalID: args[0], Permissions: perms})
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(p, func() { fmt.Printf("%s now has %s\n", p.ID, formatPermissions(p.Permissions)) })
				return nil
			})
		},
	}
	setCmd.Flags().StringVar(&setPreset, "preset", "", "Permission preset: owner, operator, or viewer")
	setCmd.Flags().StringSliceVar(&setPerms, "permissions", nil, "Explicit permissions (overrides --preset)")
	devicesCmd.AddCommand(setCmd)

	return []*cobra.Command{clientsCmd, inviteCmd, invitationsCmd, devicesCmd, newAccessLogCmd(), newMCPClientCmd()}
}

func newAccessLogCmd() *cobra.Command {
	var req protocol.AccessLogRequest
	cmd := &cobra.Command{
		Use:   "access-log",
		Short: "Show who approved, answered or stopped something, and who changed who may reach the daemon",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if req.Limit < 1 || req.Limit > 1000 {
				return errors.New("--limit goes from 1 to 1000")
			}
			return withDaemon(func(ctx context.Context, cl *client.Client) error {
				list, err := cl.AccessLog(ctx, req)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(list, func() {
					rows := make([][]string, len(list))
					for i, e := range list {
						on := e.SessionID
						if on == "" {
							on = e.Target
						}
						if e.SessionTitle != "" {
							on += " " + e.SessionTitle
						}
						rows[i] = []string{fmt.Sprint(e.ID), e.At.Local().Format("2006-01-02 15:04:05"), string(e.Action), e.By.Text(), cmdutil.OrDash(on), cmdutil.OrDash(strings.Join(strings.Fields(e.Subject), " "))}
					}
					cmdutil.PrintList([]string{"ID", "TIME", "ACTION", "BY", "ON", "ABOUT"}, rows, "Nothing recorded.")
				})
				return nil
			})
		},
	}
	cmd.Flags().StringVar(&req.SessionID, "session", "", "Only what was done to this session")
	cmd.Flags().StringVar(&req.PrincipalID, "device", "", "Only what this paired device did, by its ID, or owner")
	cmd.Flags().Int64Var(&req.Before, "before", 0, "Only entries older than the one with this ID")
	cmd.Flags().IntVar(&req.Limit, "limit", 50, "How many entries to show, at most 1000")
	return cmd
}

// newMCPClientCmd returns `kaji daemon mcp-client create`, which signs in an outside agent (Claude Code, Codex CLI or any MCP client). Revoke it with `kaji daemon devices revoke`.
func newMCPClientCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "mcp-client",
		Short: "Connect outside agents (Claude Code, Codex, other MCP clients) to this daemon",
	}
	var name, preset string
	var days int
	create := &cobra.Command{
		Use:   "create",
		Short: "Create a scoped MCP sign-in and print the client setup commands",
		RunE: func(cmd *cobra.Command, args []string) error {
			return withDaemon(func(ctx context.Context, cl *client.Client) error {
				res, err := cl.CreateMCPClient(ctx, protocol.CreateMCPClientRequest{
					Name:          name,
					Preset:        protocol.MCPClientPreset(preset),
					ExpiresInDays: days,
				})
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(res, func() {
					fmt.Printf("MCP client %s (%s, sessions up to %s), expires %s\n", res.PrincipalID, preset, res.Principal.SessionModeCeiling(), res.Principal.ExpiresAt.Local().Format(time.RFC3339))
					fmt.Printf("Endpoint (%s): %s\n", res.URLSource, res.URL)
					if res.Insecure {
						fmt.Println("Warning: plain http on a non-loopback address sends the token unencrypted.")
					}
					fmt.Println("The token is shown only once.")
					fmt.Println()
					fmt.Println("Claude Code:")
					fmt.Println("  " + res.Commands.Claude)
					fmt.Println("Codex CLI (keep " + protocol.MCPTokenEnvVar + " exported in the shell that runs Codex):")
					fmt.Println("  " + res.Commands.Codex)
					fmt.Println("Other MCP clients:")
					fmt.Println(res.Commands.Generic)
				})
				return nil
			})
		},
	}
	create.Flags().StringVar(&name, "name", "", "Name shown in Settings > Access")
	create.Flags().StringVar(&preset, "preset", string(protocol.MCPClientSupervised), "Access level: read, supervised, or full")
	create.Flags().IntVar(&days, "days", protocol.DefaultMCPClientDays, "Days until the sign-in expires (max 365)")
	cmd.AddCommand(create)
	return cmd
}
