//go:build !js

package toolcmd

import (
	"os"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/packages/daemon/agents/toolhooks"
)

// NewToolHookCmd is what Codex runs before and after its tools, see toolhooks.ServeCodex.
func NewToolHookCmd() *cobra.Command {
	return &cobra.Command{
		Use:    toolhooks.CodexSubcommand + " before|after <file> <sum>",
		Short:  "Internal: run the owner's commands around a tool of Codex",
		Hidden: true,
		Args:   cobra.ExactArgs(3),
		RunE: func(cmd *cobra.Command, args []string) error {
			if code := toolhooks.ServeCodex(cmd.Context(), args[0], args[1], args[2], cmd.InOrStdin(), cmd.OutOrStdout(), cmd.ErrOrStderr()); code != 0 {
				// The code is the answer that Codex waits for.
				os.Exit(code)
			}
			return nil
		},
	}
}
