//go:build !js

package sessioncmd

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func newSessionExportCmd() *cobra.Command {
	var full bool
	cmd := &cobra.Command{
		Use:     "export <session-id>",
		Short:   "Print a session's whole conversation as Markdown, or with --json everything the daemon keeps of it",
		Long:    "Print a session's whole conversation. Markdown has the messages and names the tools that ran, with --full also the thinking and the input and output of the tools. With --json it is every entry of the timeline as the daemon keeps it. Access keys that show by their shape are masked.",
		Example: "  kaji session export 3e01 > chat.md\n  kaji session export 3e01 --full > whole.md\n  kaji session export 3e01 --json > chat.json",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(5*time.Minute, func(ctx context.Context, cl *client.Client) error {
				var out protocol.ExportedConversation
				var err error
				if out.Session, err = cmdutil.ResolveSession(ctx, cl, args[0]); err != nil {
					return err
				}
				if out.Rows, err = fetchAllTimeline(ctx, cl, out.Session.ID); err != nil {
					return err
				}
				if len(out.Rows) == 0 {
					return fmt.Errorf("session %s has no conversation yet", out.Session.ID)
				}
				data, err := json.Marshal(out)
				if err != nil {
					return err
				}
				masked := protocol.ExportedConversation{}
				if err := json.Unmarshal([]byte(protocol.MaskKeys(string(data))), &masked); err != nil {
					return err
				}
				cmdutil.PrintOutput(masked, func() {
					write := protocol.ConversationMarkdown
					if full {
						write = protocol.ConversationMarkdownFull
					}
					fmt.Println(strings.TrimSpace(write(masked.Session, masked.Rows)))
				})
				return nil
			})
		},
	}
	cmd.Flags().BoolVar(&full, "full", false, "Markdown with the thinking and the input and output of tools")
	return cmd
}
