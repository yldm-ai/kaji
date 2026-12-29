//go:build !js

package sessioncmd

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// newSessionGoalCmd groups the goal mode commands: show, set an objective a session keeps working toward, change it or its limits, pause, resume or clear it.
func newSessionGoalCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "goal", Short: "Keep a session working toward an objective until it is verifiably done"}
	cmd.AddCommand(newGoalShowCmd(), newGoalSetCmd(), newGoalChangeCmd(), newGoalPausedCmd("pause", true), newGoalPausedCmd("resume", false), newGoalClearCmd())
	return cmd
}

func newGoalShowCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "show <session-id>",
		Short: "Show a session's goal and how far it has come",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runGoalCmd(args[0], func(ctx context.Context, cl *client.Client, sessionID string) (protocol.SessionSnapshot, error) {
				return cl.GetSession(ctx, sessionID)
			})
		},
	}
}

func newGoalSetCmd() *cobra.Command {
	var maxTurns, budgetTokens, noProgress int
	var check string
	cmd := &cobra.Command{
		Use:     "set <session-id> <objective>",
		Short:   "Set or replace a session's goal and start working on it",
		Example: `  kaji session goal set se-1 "Fix the flaky login test" --check "go test ./login"`,
		Args:    cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runGoalCmd(args[0], func(ctx context.Context, cl *client.Client, sessionID string) (protocol.SessionSnapshot, error) {
				if err := requireGoalChecks(cl, check); err != nil {
					return protocol.SessionSnapshot{}, err
				}
				return cl.SetSessionGoal(ctx, protocol.SessionGoalSetRequest{
					SessionID:       sessionID,
					Objective:       strings.Join(args[1:], " "),
					MaxTurns:        maxTurns,
					BudgetTokens:    budgetTokens,
					NoProgressLimit: noProgress,
					Check:           check,
				})
			})
		},
	}
	cmd.Flags().IntVar(&maxTurns, "max-turns", 0, "Stop after this many goal turns (0: no limit)")
	cmd.Flags().IntVar(&budgetTokens, "budget-tokens", 0, "Stop once the goal turns used this many input and output tokens (0: no limit)")
	cmd.Flags().IntVar(&noProgress, "no-progress-limit", 0, "Pause after this many consecutive goal turns without a tool call or verdict (0: no limit)")
	cmd.Flags().StringVar(&check, "check", "", goalCheckUsage)
	return cmd
}

// goalCheckUsage explains the flag --check.
const goalCheckUsage = "Command that has to exit with 0 before the goal counts as done, such as the project's tests; it runs in the session's folder for up to 10 minutes"

// requireGoalChecks refuses what an older daemon would drop without a word.
func requireGoalChecks(cl *client.Client, check string) error {
	if check != "" && !cl.ServerInfo().Features.GoalChecks {
		return errors.New("this daemon is too old for the check of a goal; update it first")
	}
	return nil
}

func newGoalChangeCmd() *cobra.Command {
	var (
		objective, check                   string
		maxTurns, budgetTokens, noProgress int
		resume                             bool
	)
	cmd := &cobra.Command{
		Use:   "change <session-id>",
		Short: "Change the objective, the limits or the check of a session's goal, keeping its turns and tokens so far",
		Example: `  kaji session goal change se-1 --max-turns 40 --resume
  kaji session goal change se-1 --objective "The tests pass and the linter is clean"
  kaji session goal change se-1 --check ""`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var req protocol.SessionGoalUpdateRequest
			for name, set := range map[string]func(){
				"objective":         func() { req.Objective = &objective },
				"max-turns":         func() { req.MaxTurns = &maxTurns },
				"budget-tokens":     func() { req.BudgetTokens = &budgetTokens },
				"no-progress-limit": func() { req.NoProgressLimit = &noProgress },
				"check":             func() { req.Check = &check },
				"resume":            func() { paused := !resume; req.Paused = &paused },
			} {
				if cmd.Flags().Changed(name) {
					set()
				}
			}
			if req == (protocol.SessionGoalUpdateRequest{}) {
				return errors.New("say what to change: --objective, --max-turns, --budget-tokens, --no-progress-limit, --check or --resume")
			}
			return runGoalCmd(args[0], func(ctx context.Context, cl *client.Client, sessionID string) (protocol.SessionSnapshot, error) {
				if err := requireGoalChecks(cl, check); err != nil {
					return protocol.SessionSnapshot{}, err
				}
				req.SessionID = sessionID
				return cl.UpdateSessionGoal(ctx, req)
			})
		},
	}
	cmd.Flags().StringVar(&objective, "objective", "", "What the session works toward")
	cmd.Flags().IntVar(&maxTurns, "max-turns", 0, "Stop after this many goal turns, counted from the start of the goal (0: no limit)")
	cmd.Flags().IntVar(&budgetTokens, "budget-tokens", 0, "Stop once the goal turns used this many input and output tokens (0: no limit)")
	cmd.Flags().IntVar(&noProgress, "no-progress-limit", 0, "Pause after this many consecutive goal turns without a tool call or verdict (0: no limit)")
	cmd.Flags().StringVar(&check, "check", "", goalCheckUsage+"; empty removes it")
	cmd.Flags().BoolVar(&resume, "resume", false, "Also continue a goal that stopped, such as one at its limit")
	return cmd
}

func newGoalPausedCmd(use string, paused bool) *cobra.Command {
	short := "Stop sending goal turns after the current one"
	if !paused {
		short = "Continue a paused, blocked or limited goal"
	}
	return &cobra.Command{
		Use:   use + " <session-id>",
		Short: short,
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runGoalCmd(args[0], func(ctx context.Context, cl *client.Client, sessionID string) (protocol.SessionSnapshot, error) {
				return cl.UpdateSessionGoal(ctx, protocol.SessionGoalUpdateRequest{SessionID: sessionID, Paused: &paused})
			})
		},
	}
}

func newGoalClearCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "clear <session-id>",
		Short: "Remove a session's goal and stop its running goal turn",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runGoalCmd(args[0], func(ctx context.Context, cl *client.Client, sessionID string) (protocol.SessionSnapshot, error) {
				return cl.ClearSessionGoal(ctx, sessionID)
			})
		},
	}
}

// goalLabel is a goal in one line: its status, the turns it took so far and the objective; "" without a goal.
func goalLabel(g *protocol.SessionGoal) string {
	if g == nil {
		return ""
	}
	turns := fmt.Sprint(g.Turns)
	if g.MaxTurns > 0 {
		turns += fmt.Sprintf("/%d", g.MaxTurns)
	}
	return fmt.Sprintf("%s (turn %s): %s", g.Status, turns, g.Objective)
}

// runGoalCmd resolves the session, applies one goal request and prints the goal it leaves.
func runGoalCmd(ref string, apply func(ctx context.Context, cl *client.Client, sessionID string) (protocol.SessionSnapshot, error)) error {
	ctx, cancel := context.WithTimeout(context.Background(), cmdutil.RequestTimeout)
	defer cancel()
	cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
	if err != nil {
		return err
	}
	defer cl.Close()
	a, err := cmdutil.ResolveSession(ctx, cl, ref)
	if err != nil {
		return err
	}
	a, err = apply(ctx, cl, a.ID)
	if err != nil {
		return err
	}
	out := map[string]any{"sessionId": a.ID, "goal": a.Goal}
	cmdutil.PrintOutput(out, func() {
		g := a.Goal
		if g == nil {
			fmt.Printf("%s has no goal\n", a.ID)
			return
		}
		fmt.Printf("%s goal %s\n", a.ID, goalLabel(g))
		if g.LastReason != "" {
			fmt.Printf("  %s\n", g.LastReason)
		}
		if g.Check != "" {
			fmt.Printf("  check: %s\n", g.Check)
		}
		if g.CheckOutput != "" {
			fmt.Println(g.CheckOutput)
		}
	})
	return nil
}
