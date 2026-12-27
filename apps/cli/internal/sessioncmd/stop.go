//go:build !js

package sessioncmd

import (
	"context"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
)

func NewStopCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "stop <session-id>",
		Short: "Stop a session and everything it started",
		Long:  "Stop a session: its running turn, the subagents it started, theirs, and its swarms. Files, worktrees and conversations stay. It rests until you send it a message. Sessions you started or went on with yourself are not stopped.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			ag, err := cmdutil.ResolveSession(ctx, cl, args[0])
			if err != nil {
				return err
			}
			if err := cl.AbortSession(ctx, ag.ID); err != nil {
				return err
			}
			cmdutil.PrintDone("stopped", ag.ID, "Stopped "+ag.ID)
			return nil
		},
	}
}
