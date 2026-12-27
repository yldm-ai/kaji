//go:build !js

package toolcmd

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func newProviderAddModelCmd() *cobra.Command {
	var name string
	cmd := &cobra.Command{
		Use:   "add-model <provider> <model>",
		Short: "List a model that the provider does not report itself",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			model := strings.TrimSpace(args[1])
			if model == "" {
				return errors.New("the model cannot be empty")
			}
			return editProviderModels(args[0], func(p protocol.ProviderSnapshotEntry, conf *protocol.ProviderUserConf) error {
				if p.IsNSGoBot() || p.ModelsComplete {
					return fmt.Errorf("%s runs only the models it lists", p.Provider)
				}
				conf.AddModel(model, strings.TrimSpace(name))
				return nil
			}, func(provider string) { cmdutil.PrintDone("added", model, "Added "+model+" to "+provider) })
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "Name to show (default: the model's ID)")
	return cmd
}

func newProviderRemoveModelCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "remove-model <provider> <model>",
		Short: "Remove a model that add-model listed",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return editProviderModels(args[0], func(p protocol.ProviderSnapshotEntry, conf *protocol.ProviderUserConf) error {
				if !conf.RemoveModel(args[1]) {
					return fmt.Errorf("%s was not added to %s by hand", args[1], p.Provider)
				}
				return nil
			}, func(provider string) { cmdutil.PrintDone("removed", args[1], "Removed "+args[1]+" from "+provider) })
		},
	}
}

// editProviderModels changes the settings of a provider with edit, and calls done with its ID once they are saved.
func editProviderModels(id string, edit func(protocol.ProviderSnapshotEntry, *protocol.ProviderUserConf) error, done func(string)) error {
	return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
		p, err := cmdutil.FindProvider(ctx, cl, id)
		if err != nil {
			return err
		}
		cfg, err := cl.GetDaemonConfig(ctx)
		if err != nil {
			return err
		}
		conf := cfg.Providers[p.Provider]
		if err := edit(p, &conf); err != nil {
			return err
		}
		if cfg.Providers = maps.Clone(cfg.Providers); cfg.Providers == nil {
			cfg.Providers = make(map[string]protocol.ProviderUserConf)
		}
		cfg.Providers[p.Provider] = conf
		if _, err := cl.SetDaemonConfig(ctx, cfg); err != nil {
			return err
		}
		done(p.Provider)
		return nil
	})
}
