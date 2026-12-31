//go:build !js

package automationcmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type proposedSkill struct {
	SessionID string `json:"sessionId"`
	protocol.SkillProposal
}

// proposedSkillCommands adds the skills that sessions offer to `kaji skill`.
func proposedSkillCommands() []*cobra.Command {
	proposedCmd := &cobra.Command{
		Use:   "proposed",
		Short: "List the skills that sessions offer for later ones",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				sessions, err := cl.ListSessions(ctx, "", true)
				if err != nil {
					return err
				}
				list := []proposedSkill{}
				for _, a := range sessions {
					if a.SkillProposal != nil {
						list = append(list, proposedSkill{a.ID, *a.SkillProposal})
					}
				}
				slices.SortFunc(list, func(a, b proposedSkill) int { return a.CreatedAt.Compare(b.CreatedAt) })
				cmdutil.PrintOutput(list, func() {
					if len(list) == 0 {
						fmt.Println("No session offers a skill.")
					}
					for _, p := range list {
						fmt.Printf("%s  %s\n  %s\n", p.SessionID, p.Name, cmdutil.OneLine(p.Description, 200))
					}
				})
				return nil
			})
		},
	}

	var yes bool
	acceptCmd := &cobra.Command{
		Use:   "accept <session-id>",
		Short: "Read the skill a session offers and install it for every agent",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withProposal(args[0], func(ctx context.Context, cl *client.Client, id string, p protocol.SkillProposal) error {
				if !yes {
					if cmdutil.OutputFormat() != cmdutil.FormatTable {
						return errors.New("pass --yes to install with this output format")
					}
					fmt.Fprintf(cmdutil.Stdout, "%s\n%s\n\n%s\n\n", p.Name, p.Description, p.Instructions)
					if !cmdutil.Confirm("Sessions will follow what is written there. Install it?") {
						return errors.New("nothing was installed (pass --yes to skip the question)")
					}
				}
				_, err := cl.ResolveSkillProposal(ctx, protocol.SessionSkillProposalResolveRequest{SessionID: id, ProposalID: p.ID, Install: true, Name: p.Name, Description: p.Description, Instructions: p.Instructions})
				if err == nil {
					cmdutil.PrintDone("installed", p.Name, "Installed "+p.Name)
				}
				return err
			})
		},
	}
	acceptCmd.Flags().BoolVarP(&yes, "yes", "y", false, "Install without showing the skill and asking")

	declineCmd := &cobra.Command{
		Use:   "decline <session-id>",
		Short: "Decline the skill a session offers",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withProposal(args[0], func(ctx context.Context, cl *client.Client, id string, p protocol.SkillProposal) error {
				_, err := cl.ResolveSkillProposal(ctx, protocol.SessionSkillProposalResolveRequest{SessionID: id, ProposalID: p.ID})
				if err == nil {
					cmdutil.PrintDone("declined", p.Name, "Declined "+p.Name)
				}
				return err
			})
		},
	}
	return []*cobra.Command{proposedCmd, acceptCmd, declineCmd}
}

// withProposal runs fn with the skill that the session ref names offers. It refuses a session, which nobody would have asked; that is a guard against eagerness, not a boundary: a program with the user's rights can clear the variable.
func withProposal(ref string, fn func(ctx context.Context, cl *client.Client, id string, p protocol.SkillProposal) error) error {
	if os.Getenv("KAJI_SESSION_ID") != "" {
		return errors.New("a session cannot decide about the skills of later sessions; ask the user to run this command")
	}
	return cmdutil.WithClient(2*protocol.RepositorySkillTimeout, func(ctx context.Context, cl *client.Client) error {
		a, err := cmdutil.ResolveSession(ctx, cl, ref)
		if err != nil {
			return err
		}
		if a.SkillProposal == nil {
			return fmt.Errorf("%s offers no skill", a.ID)
		}
		return fn(ctx, cl, a.ID, *a.SkillProposal)
	})
}
