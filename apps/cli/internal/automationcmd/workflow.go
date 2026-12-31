//go:build !js

package automationcmd

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func NewWorkflowCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "workflow", Short: "Manage and execute YAML workflows"}

	lsCmd := &cobra.Command{
		Use:   "ls",
		Short: "List saved workflows",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			list, err := cl.ListWorkflows(ctx)
			if err != nil {
				return err
			}
			cmdutil.PrintOutput(list, func() {
				if len(list) == 0 {
					fmt.Println("No workflows.")
				}
				for _, w := range list {
					paused := ""
					if w.Paused {
						paused = " paused"
					}
					fmt.Printf("%-14s %-24s steps=%d%s\n", w.ID, w.Name, len(w.Steps)+len(w.States), paused)
				}
			})
			return nil
		},
	}

	applyCmd := &cobra.Command{
		Use:   "apply <workflow.yaml>",
		Short: "Save or update a workflow from a YAML file",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			b, err := os.ReadFile(args[0])
			if err != nil {
				return err
			}
			// The file may name its folder itself. The current directory is only for one that does not, and means nothing on another computer.
			wd := ""
			if !cmdutil.TargetsRemoteHost() {
				wd, _ = os.Getwd()
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			wf, err := cl.SaveWorkflow(ctx, protocol.WorkflowSpec{YAMLSource: string(b), Cwd: wd})
			if err != nil {
				return err
			}
			cmdutil.PrintOutput(wf, func() { fmt.Printf("Saved workflow %s (%s)\n", wf.ID, wf.Name) })
			return nil
		},
	}

	var cwd string
	var inputs []string
	runCmd := &cobra.Command{
		Use:   "run <workflow-id>",
		Short: "Execute a saved workflow",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			vars, err := parseInputs(inputs)
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			dir, err := workflowRunDir(ctx, cl, args[0], cwd)
			if err != nil {
				return err
			}
			run, err := cl.RunWorkflow(ctx, args[0], dir, vars)
			if err != nil {
				return err
			}
			cmdutil.PrintOutput(run, func() { fmt.Printf("Started workflow run %s (%s)\n", run.ID, run.Status) })
			return nil
		},
	}
	runCmd.Flags().StringVar(&cwd, "cwd", "", "Working directory (default: the workflow's own, or the current one for a workflow without)")
	runCmd.Flags().StringArrayVar(&inputs, "input", nil, "Workflow input as key=value (repeatable)")

	runsCmd := &cobra.Command{
		Use:   "runs [workflow-id]",
		Short: "List workflow execution history",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			wfID := ""
			if len(args) == 1 {
				wfID = args[0]
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			runs, err := cl.ListWorkflowRuns(ctx, wfID, 20)
			if err != nil {
				return err
			}
			cmdutil.PrintOutput(runs, func() {
				if len(runs) == 0 {
					fmt.Println("No runs.")
				}
				for _, r := range runs {
					fmt.Printf("%-14s %-10s %-20s %s\n", r.ID, r.Status, r.Name, r.StartedAt.Local().Format(time.DateTime))
				}
			})
			return nil
		},
	}

	cmd.AddCommand(lsCmd, applyCmd, runCmd, runsCmd)
	cmd.AddCommand(workflowRunCommands()...)
	return cmd
}

func NewSkillCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "skill", Short: "Discover agent skills and install Kaji's own or those of a repository"}
	var cwd string
	lsCmd := &cobra.Command{
		Use:   "ls",
		Short: "List discovered skills",
		RunE: func(cmd *cobra.Command, args []string) error {
			cwd, err := cmdutil.WorkingDir(cwd)
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			list, err := cl.ListSkills(ctx, cwd)
			if err != nil {
				return err
			}
			cfg, err := cl.GetDaemonConfig(ctx)
			if err != nil {
				return err
			}
			cmdutil.PrintOutput(list, func() {
				for _, sk := range list {
					name := sk.Name
					if !cfg.SkillEnabled(sk) {
						name += " (off)"
					}
					fmt.Printf("%-10s %-22s %s\n", sk.Source, name, sk.Description)
					if len(sk.Agents) > 0 {
						fmt.Printf("%-10s %-22s read by %s\n", "", "", strings.Join(sk.Agents, ", "))
					}
				}
			})
			return nil
		},
	}
	lsCmd.Flags().StringVar(&cwd, "cwd", "", "Workspace directory")
	cmd.AddCommand(lsCmd)
	cmd.AddCommand(skillInstallCommands()...)
	cmd.AddCommand(switchSkillCommands()...)
	cmd.AddCommand(repositorySkillCommands()...)
	cmd.AddCommand(proposedSkillCommands()...)
	return cmd
}

// workflowRunDir is the directory that a run gets from the command line. It is empty when the workflow has a folder of its own, where its trigger runs it as well.
func workflowRunDir(ctx context.Context, cl *client.Client, id, explicit string) (string, error) {
	if explicit != "" {
		return cmdutil.WorkingDir(explicit)
	}
	list, err := cl.ListWorkflows(ctx)
	if err != nil {
		return "", err
	}
	if slices.ContainsFunc(list, func(w protocol.WorkflowSpec) bool { return w.ID == id && w.Cwd == "" }) && !cmdutil.TargetsRemoteHost() {
		return os.Getwd()
	}
	return "", nil
}
