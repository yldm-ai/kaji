//go:build !js

package toolcmd

import (
	"context"
	"fmt"
	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
	"os"
)

func NewGitHubTokenCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "github-token", Short: "Manage encrypted GitHub API tokens"}
	add := &cobra.Command{Use: "add [label]", Args: cobra.MaximumNArgs(1), Short: "Add a token from a non-echoing prompt or stdin", RunE: func(cmd *cobra.Command, args []string) error {
		label := ""
		if len(args) == 1 {
			label = args[0]
		}
		value, err := ReadSecretValue(os.Stdin, os.Stderr, "GitHub token")
		if err != nil {
			return err
		}
		return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
			t, err := cl.AddGitHubToken(ctx, protocol.GitHubTokenAddRequest{Label: label, Value: value})
			if err != nil {
				return err
			}
			cmdutil.PrintOutput(t, func() { fmt.Printf("Added %s\n", t.ID) })
			return nil
		})
	}}
	ls := &cobra.Command{Use: "ls", Short: "List token IDs and rate-limit status without values", RunE: func(cmd *cobra.Command, args []string) error {
		return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
			list, err := cl.GitHubTokens(ctx)
			if err != nil {
				return err
			}
			if list == nil {
				list = []protocol.GitHubTokenInfo{}
			}
			cmdutil.PrintOutput(list, func() {
				rows := make([][]string, 0, len(list))
				for _, t := range list {
					remaining := "-"
					if t.Remaining != nil {
						remaining = fmt.Sprint(*t.Remaining)
					}
					rows = append(rows, []string{t.ID, t.Label, remaining})
				}
				cmdutil.PrintList([]string{"ID", "LABEL", "REMAINING"}, rows, "No tokens.")
			})
			return nil
		})
	}}
	rm := &cobra.Command{Use: "rm <id>", Args: cobra.ExactArgs(1), Short: "Remove a token by ID", RunE: func(cmd *cobra.Command, args []string) error {
		return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
			ok, err := cl.RemoveGitHubToken(ctx, args[0])
			if err != nil {
				return err
			}
			if !ok {
				return fmt.Errorf("no GitHub token %s", args[0])
			}
			cmdutil.PrintDone("removed", args[0], "Removed "+args[0])
			return nil
		})
	}}
	cmd.AddCommand(add, ls, rm)
	return cmd
}
