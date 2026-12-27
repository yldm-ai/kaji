//go:build !js

package toolcmd

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strconv"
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

func newProviderSetModelCmd() *cobra.Command {
	var facts protocol.ModelFacts
	var price protocol.ModelPrice
	var reset bool
	cmd := &cobra.Command{
		Use:   "set-model <provider> <model>",
		Short: "Say what a model of Kaji's own agent costs and how much it holds",
		Long:  "Say what a model of Kaji's own agent costs and how much context it holds, for a model whose service does not tell. The cost limits of a session hold only for a model whose price is known. Prices are in USD for a million tokens; 0 for both input and output is a free model.",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			model, given := strings.TrimSpace(args[1]), cmd.Flags().Changed
			if model == "" {
				return errors.New("the model cannot be empty")
			}
			if !reset && !given("context") && !given("input") && !given("output") && !given("cached") {
				return errors.New("give --context, --input and --output, or --reset")
			}
			if given("input") != given("output") || given("cached") && !given("input") {
				return errors.New("a price needs both --input and --output")
			}
			return editProviderModels(args[0], func(p protocol.ProviderSnapshotEntry, conf *protocol.ProviderUserConf) error {
				if !p.IsKajiAgent() {
					return fmt.Errorf("%s works out its costs itself", p.Provider)
				}
				next := conf.ModelFacts[model]
				if reset {
					next = protocol.ModelFacts{}
				}
				if given("context") {
					next.ContextWindow = facts.ContextWindow
				}
				if given("input") {
					next.Price = &price
				}
				conf.SetModelFacts(model, next)
				return conf.ValidateModelFacts()
			}, func(provider string) { cmdutil.PrintDone("set", model, "Set "+model+" of "+provider) })
		},
	}
	cmd.Flags().IntVar(&facts.ContextWindow, "context", 0, "How many tokens the model holds, 0 to leave it to the service")
	cmd.Flags().Float64Var(&price.Input, "input", 0, "USD for a million input tokens")
	cmd.Flags().Float64Var(&price.Output, "output", 0, "USD for a million output tokens")
	cmd.Flags().Float64Var(&price.CachedInput, "cached", 0, "USD for a million input tokens read from the cache (default: as --input)")
	cmd.Flags().BoolVar(&reset, "reset", false, "Forget what was said of the model before")
	return cmd
}

// modelFactColumns are the context and the prices of a model, with a dash for what is not known.
func modelFactColumns(m protocol.AgentModelDefinition) []string {
	out := []string{"-", "-", "-"}
	if m.ContextWindowMaxTokens > 0 {
		out[0] = strconv.Itoa(m.ContextWindowMaxTokens)
	}
	if m.Price != nil {
		out[1], out[2] = "$"+strconv.FormatFloat(m.Price.Input, 'f', -1, 64), "$"+strconv.FormatFloat(m.Price.Output, 'f', -1, 64)
	}
	return out
}

// editProviderModels changes the settings of a provider with edit, and calls done with its ID once they are saved.
func editProviderModels(id string, edit func(protocol.ProviderSnapshotEntry, *protocol.ProviderUserConf) error, done func(string)) error {
	return editProvider(id, func(_ protocol.ServerInfoPayload, p protocol.ProviderSnapshotEntry, conf *protocol.ProviderUserConf) error {
		return edit(p, conf)
	}, done)
}

// editProvider is editProviderModels for an edit that depends on what the daemon can do.
func editProvider(id string, edit func(protocol.ServerInfoPayload, protocol.ProviderSnapshotEntry, *protocol.ProviderUserConf) error, done func(string)) error {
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
		if err := edit(cl.ServerInfo(), p, &conf); err != nil {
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
