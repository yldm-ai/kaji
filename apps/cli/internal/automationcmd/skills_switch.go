//go:build !js

package automationcmd

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// switchSkillCommands are on and off, which decide on a computer which skills its sessions have.
func switchSkillCommands() []*cobra.Command {
	command := func(use, short string, on bool) *cobra.Command {
		var cwd string
		cmd := &cobra.Command{
			Use:   use + " <skill>...",
			Short: short,
			Long:  short + ". A skill goes by the name of its folder, in every folder that has one of this name; the files stay as they are. Kaji's own agent, Claude Code and Codex follow it from the next turn on, in sessions of Kaji.",
			Args:  cobra.MinimumNArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				cwd, err := cmdutil.WorkingDir(cwd)
				if err != nil {
					return err
				}
				return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
					if !cl.ServerInfo().Features.DisabledSkills {
						return errors.New("the daemon is too old to switch skills off")
					}
					list, err := cl.ListSkills(ctx, cwd)
					if err != nil {
						return err
					}
					cfg, err := cl.GetDaemonConfig(ctx)
					if err != nil {
						return err
					}
					for _, name := range args {
						i := slices.IndexFunc(list, func(sk protocol.AgentSkill) bool {
							return sk.Path != "" && (sk.Folder() == name || strings.EqualFold(sk.Name, name))
						})
						switch {
						case i >= 0:
							name = list[i].Folder()
						case slices.ContainsFunc(list, func(sk protocol.AgentSkill) bool { return strings.EqualFold(sk.Name, name) }):
							return fmt.Errorf("%s is a part of Kaji and of no folder, so it cannot be switched on or off", name)
						case !on || !slices.Contains(cfg.DisabledSkills, name):
							return fmt.Errorf("there is no skill %q here; kaji skill ls lists them", name)
						}
						cfg.SetSkillEnabled(name, on)
					}
					if cfg, err = cl.SetDaemonConfig(ctx, cfg); err != nil {
						return err
					}
					cmdutil.PrintOutput(map[string][]string{"disabledSkills": cfg.DisabledSkills}, func() {
						if len(cfg.DisabledSkills) == 0 {
							fmt.Println("Every skill is on.")
							return
						}
						fmt.Println("Off: " + strings.Join(cfg.DisabledSkills, ", "))
					})
					return nil
				})
			},
		}
		cmd.Flags().StringVar(&cwd, "cwd", "", "Workspace directory")
		return cmd
	}
	return []*cobra.Command{
		command("on", "Give sessions on this computer a skill again", true),
		command("off", "Let sessions on this computer do without a skill", false),
	}
}
