package toolcmd

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/yldm-ai/kaji/packages/daemon/screen/remotedesktop"
)

// NewScreenGrantCmd prints whether macOS lets a new process of Kaji record the screen; the daemon asks it, since macOS keeps telling a running process what it said first.
func NewScreenGrantCmd() *cobra.Command {
	return &cobra.Command{
		Use:    remotedesktop.ScreenGrantUse,
		Short:  "Internal check of the Screen Recording grant",
		Hidden: true,
		Args:   cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			_, err := fmt.Fprintln(cmd.OutOrStdout(), remotedesktop.ScreenPermission())
			return err
		},
	}
}
