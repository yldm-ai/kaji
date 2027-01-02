//go:build !js

package sessioncmd

import (
	"cmp"
	"context"
	"fmt"
	"time"

	"github.com/spf13/cobra"

	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func newControlBrainCmd() *cobra.Command {
	var req protocol.ControlBrainRequest
	most := 20
	cmd := &cobra.Command{
		Use:   "brain",
		Short: "Show what the brain of the fleet does by itself, and what it leaves to you",
		Long:  "The brain runs in the control center. It answers sessions that wait, has conflicts, failures and rejected tasks repaired, has what is In Review checked on a real machine, puts duplicates away and asks the cloud pool for a node when no host has room. Permissions, credentials, new spending and deletions stay with you and are listed first. Turn it on with kaji daemon config set control_center.brain.enabled true, or only watch what it would do with control_center.brain.dry_run true.",
		Example: "  kaji control brain\n" +
			"  kaji control brain --look\n" +
			"  kaji control brain --retry review:tk-1a2b",
		Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			return withControlCenter(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				st, err := cl.ControlBrain(ctx, req)
				if protocol.IsUnsupportedRPCError(err) {
					return fmt.Errorf("the control computer runs a Kaji without a brain; update it first")
				}
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(st, func() { printBrain(st, most, time.Now()) })
				return nil
			})
		},
	}
	cmd.Flags().BoolVar(&req.Look, "look", false, "Have it look around now instead of at its next interval")
	cmd.Flags().StringVar(&req.Retry, "retry", "", "Hand a case that was left to you back to it")
	cmd.Flags().IntVar(&most, "last", most, "How many of the last things it did to show")
	return cmd
}

func printBrain(st protocol.ControlBrainStatus, most int, now time.Time) {
	switch {
	case !st.Enabled:
		fmt.Println("The brain is off: kaji daemon config set control_center.brain.enabled true")
	case st.LastAt == nil:
		fmt.Println("The brain is on and did not look around yet.")
	default:
		mode := ""
		if st.DryRun {
			mode = " It only writes down what it would do (control_center.brain.dry_run)."
		}
		fmt.Printf("The brain is on and looked around %s ago.%s\n", protocol.PlainAge(now.Sub(*st.LastAt)), mode)
	}
	if st.Error != "" {
		fmt.Println("The last look failed: " + st.Error)
	}
	if len(st.Persons) > 0 {
		fmt.Println("\nLeft to you:")
		rows := make([][]string, 0, len(st.Persons))
		for _, c := range st.Persons {
			rows = append(rows, []string{protocol.PlainAge(now.Sub(c.Since)), c.Case, cmdutil.OneLine(c.Subject, 70), cmdutil.OneLine(c.Why, 200)})
		}
		cmdutil.PrintTable([]string{"SINCE", "CASE", "WHAT", "WHY"}, rows)
	}
	if len(st.Workers) > 0 {
		fmt.Println("\nIts sessions:")
		rows := make([][]string, 0, len(st.Workers))
		for _, w := range st.Workers {
			rows = append(rows, []string{cmp.Or(w.SessionID, "waits for a host"), cmdutil.OrDash(w.HostName), cmdutil.OneLine(w.Title, 80), protocol.PlainAge(now.Sub(w.StartedAt))})
		}
		cmdutil.PrintTable([]string{"SESSION", "HOST", "TITLE", "SINCE"}, rows)
	}
	if log := st.Log[:min(most, len(st.Log))]; len(log) > 0 {
		fmt.Println("\nWhat it did last:")
		rows := make([][]string, 0, len(log))
		for _, e := range log {
			did := e.Did
			if e.DryRun {
				did = "would: " + did
			}
			rows = append(rows, []string{e.At.Local().Format("01-02 15:04"), did, cmdutil.OneLine(e.Subject, 60), cmdutil.OneLine(brainDetail(e), 160)})
		}
		cmdutil.PrintTable([]string{"AT", "DID", "WHAT", "TEXT OR REASON"}, rows)
	}
}

// brainDetail is what matters most about an entry: what was said, and where something failed or was decided, why.
func brainDetail(e protocol.BrainEntry) string {
	switch {
	case e.Did == protocol.BrainFailed:
		return cmp.Or(e.Why, e.Text)
	case e.Did == protocol.BrainSettled && e.Text != "" && e.Why != "":
		return e.Text + ": " + e.Why
	}
	return cmp.Or(e.Text, e.Why)
}
