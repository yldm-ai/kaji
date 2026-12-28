//go:build !js

package automationcmd

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func newScheduleRuntimeCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "runtime",
		Short: "Show the runs working now, the schedules waiting for a slot and those deferred",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return withScheduleClient(func(ctx context.Context, cl *client.Client) error {
				snap, err := cl.ScheduleRuntime(ctx)
				if err != nil {
					return err
				}
				names := map[string]string{}
				deferred := map[string]string{}
				if !cmdutil.StructuredOutput() {
					list, err := cl.ListSchedules(ctx)
					if err != nil {
						return err
					}
					for _, sc := range list {
						names[sc.ID], deferred[sc.ID] = sc.Name, deferredLabel(sc.Deferred)
					}
				}
				var ids []string
				for _, r := range snap.InFlight {
					ids = append(ids, r.ScheduleID)
				}
				ids = slices.Concat(ids, snap.Waiting, snap.Deferred)
				cmdutil.PrintOutputIDs(snap, ids, func() {
					fmt.Printf("Slots: %d of %d in use\n", snap.SlotsInUse, snap.MaxConcurrentRuns)
					if snap.Spend != nil {
						fmt.Println("Automations today: " + spendLabel(*snap.Spend))
					}
					var rows [][]string
					for _, r := range snap.InFlight {
						rows = append(rows, []string{r.ScheduleID, cmdutil.OrDash(names[r.ScheduleID]), r.Phase, cmdutil.OrDash(r.SessionID), "since " + formatOptTime(&r.StartedAt)})
					}
					for _, id := range snap.Waiting {
						rows = append(rows, []string{id, cmdutil.OrDash(names[id]), "waiting", "-", "for a free slot"})
					}
					for _, id := range snap.Deferred {
						rows = append(rows, []string{id, cmdutil.OrDash(names[id]), "deferred", "-", cmdutil.OrDash(deferred[id])})
					}
					if len(rows) > 0 {
						cmdutil.PrintTable([]string{"SCHEDULE ID", "NAME", "STATE", "SESSION", "NOTE"}, rows)
					}
				})
				return nil
			})
		},
	}
}

// spendLabel says what the automations of the host spent today, whose cost is not known, and until when they stop.
func spendLabel(s protocol.AutomationSpend) string {
	label := fmt.Sprintf("$%.2f spent", s.SpentUSD)
	if s.LimitUSD > 0 {
		label = fmt.Sprintf("$%.2f of $%.2f spent", s.SpentUSD, s.LimitUSD)
	}
	if n := s.UnpricedTurns(); n > 0 {
		label += fmt.Sprintf(", %d turns without a known cost (%s)", n, strings.Join(s.UnpricedProviders(), ", "))
	}
	if s.StoppedUntil != nil {
		label += ", the budget of the day is used up: they go on at " + formatOptTime(s.StoppedUntil)
	}
	return label
}
