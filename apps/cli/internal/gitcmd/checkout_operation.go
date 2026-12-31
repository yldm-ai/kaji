//go:build !js

package gitcmd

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

// operateCheckout sends a CheckoutOperationRequest and says beside the result what else happened to the user's changes.
func operateCheckout(ctx context.Context, cl *client.Client, req protocol.CheckoutOperationRequest, done func(protocol.CheckoutOperationResponse) string) error {
	resp, err := cl.CheckoutOperation(ctx, req)
	if err != nil && resp.Error == nil {
		return err
	}
	cmdutil.PrintOutput(resp, func() {
		for _, c := range resp.Skipped {
			fmt.Printf("Left out %s: the branch has its changes already\n", c)
		}
		if err == nil {
			fmt.Println(done(resp))
		}
		if resp.KeptRef != "" {
			fmt.Printf("What %s held is kept in %s\n", strings.Join(resp.KeptFiles, ", "), resp.KeptRef)
		}
		if resp.StashKept {
			fmt.Println("The changes that git had set aside before do not fit the files now. They are in the stash: git stash pop")
		}
	})
	return describeCheckoutError(err)
}

// knowsOperations fails for a daemon that is too old for a CheckoutOperationRequest.
func knowsOperations(cl *client.Client) error {
	if !cl.ServerInfo().Features.CheckoutOperation {
		return errors.New("the daemon is too old for this; update it, or use git's own --continue and --abort in the checkout")
	}
	return nil
}

func newCheckoutContinueCmd(cwd *string) *cobra.Command {
	return &cobra.Command{
		Use:   "continue",
		Short: "Go on with the merge, rebase or cherry-pick that waits here, once its conflicts are resolved and staged",
		Long:  "Go on with the merge, rebase or cherry-pick that waits here, once its conflicts are resolved and staged. No editor opens: each commit gets the message that git prepared. A commit whose changes the branch has already is left out and named. It fails when it stops at the next conflict or a commit hook refuses, and the operation waits on.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return withCheckoutClient(cwd, 5*time.Minute, func(ctx context.Context, cl *client.Client) error {
				if err := knowsOperations(cl); err != nil {
					return err
				}
				return operateCheckout(ctx, cl, protocol.CheckoutOperationRequest{Cwd: *cwd, Action: protocol.CheckoutOperationContinue}, func(resp protocol.CheckoutOperationResponse) string {
					switch {
					case resp.Waiting && resp.At != "":
						return fmt.Sprintf("The %s went on and waits again, at %s", resp.Operation, resp.At)
					case resp.Waiting:
						return fmt.Sprintf("The %s went on and waits again", resp.Operation)
					}
					return fmt.Sprintf("Finished the %s", resp.Operation)
				})
			})
		},
	}
}

func newCheckoutAbortCmd(cwd *string) *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "abort",
		Short: "Give up the merge, rebase or cherry-pick that waits here, after a confirmation",
		Long:  "Give up the merge, rebase or cherry-pick that waits here and put the checkout back to how it was before, after a confirmation. The conflicts resolved so far are lost. Changes that were there before stay.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			req := protocol.CheckoutOperationRequest{Action: protocol.CheckoutOperationAbort}
			if !yes {
				var st protocol.CheckoutStatus
				if err := withCheckoutClient(cwd, time.Minute, func(ctx context.Context, cl *client.Client) (err error) {
					st, err = cl.CheckoutStatus(ctx, *cwd, "")
					return err
				}); err != nil {
					return err
				}
				// Without an operation there is nothing to ask about, and the daemon says why.
				if req.Operation = st.Operation; req.Operation != "" && !cmdutil.Confirm(fmt.Sprintf("Abort the %s in %s? The conflicts resolved so far are lost.", st.Operation, *cwd)) {
					return errors.New("abort canceled")
				}
			}
			return withCheckoutClient(cwd, changeTimeout, func(ctx context.Context, cl *client.Client) error {
				if err := knowsOperations(cl); err != nil {
					return err
				}
				req.Cwd = *cwd
				return operateCheckout(ctx, cl, req, func(resp protocol.CheckoutOperationResponse) string {
					return fmt.Sprintf("Aborted the %s", resp.Operation)
				})
			})
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "Abort without asking for confirmation")
	return cmd
}
