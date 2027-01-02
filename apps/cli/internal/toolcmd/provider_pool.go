//go:build !js

package toolcmd

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func newProviderPoolCmd() *cobra.Command {
	var refresh bool
	cmd := &cobra.Command{
		Use:   "pool [claude|codex|antigravity|grok]",
		Short: "Show local multi-account subscription pools, quota order, and EveryAPI overflow status",
		Long: `Show the local subscription accounts configured for Claude Code, Codex, Antigravity, and Grok,
their remaining quota order, exhaustion cooldowns, and EveryAPI overflow readiness.
All subscription credentials remain strictly local on this host.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			kind := ""
			if len(args) == 1 {
				kind = strings.ToLower(strings.TrimSpace(args[0]))
				if !protocol.IsAccountPoolKind(kind) {
					return fmt.Errorf("unknown pool kind %q (use %s)", kind, strings.Join(protocol.AccountPoolKinds, ", "))
				}
			}
			timeout := 15 * time.Second
			if refresh {
				timeout = 30 * time.Second
			}
			return cmdutil.WithClient(timeout, func(ctx context.Context, cl *client.Client) error {
				status, err := cl.ProviderPoolStatus(ctx, kind, refresh)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(status, func() {
					printProviderPoolStatus(status)
				})
				return nil
			})
		},
	}
	cmd.Flags().BoolVar(&refresh, "refresh", false, "Refresh provider quota readings before displaying pool status")
	return cmd
}

func printProviderPoolStatus(status protocol.ProviderPoolStatus) {
	stateLabel := "disabled"
	if status.Enabled {
		stateLabel = "enabled"
	}
	fmt.Fprintf(cmdutil.Stdout, "Account pool: %s (credentials local only)\n", stateLabel)
	var rows [][]string
	for _, pool := range status.Pools {
		for _, acct := range pool.Accounts {
			state := poolEntryState(acct)
			quota := "-"
			if acct.HasQuota {
				quota = fmt.Sprintf("%.0f%% used", acct.UsedPercent)
			}
			reset := "-"
			if acct.ResetAt != nil {
				reset = acct.ResetAt.Local().Format("15:04")
			} else if acct.CooldownUntil != nil {
				reset = acct.CooldownUntil.Local().Format("15:04")
			}
			dir := acct.AccountDir
			if dir == "" {
				dir = "default"
			}
			rows = append(rows, []string{pool.Kind, acct.Provider, state, quota, reset, dir})
		}
		if pool.Overflow != nil {
			ovState := "unavailable"
			switch {
			case pool.Overflow.Disabled:
				ovState = "disabled"
			case pool.OverflowActive:
				ovState = "overflow (active)"
			case pool.Overflow.Ready:
				ovState = "overflow (standby)"
			}
			rows = append(rows, []string{pool.Kind, pool.Overflow.Provider, ovState, "-", "-", "everyapi"})
		}
	}
	cmdutil.PrintList([]string{"POOL", "ACCOUNT", "STATE", "QUOTA", "RESET", "FOLDER"}, rows, "No subscription pools configured.")
}

func poolEntryState(acct protocol.AccountPoolEntry) string {
	switch {
	case acct.Disabled:
		return "disabled"
	case acct.SignedOut:
		return "signed out"
	case !acct.Ready:
		return "unavailable"
	case acct.Exhausted:
		return "exhausted"
	case acct.Selected:
		return "ready (next)"
	default:
		return "ready"
	}
}
