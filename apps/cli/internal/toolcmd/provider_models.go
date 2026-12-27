//go:build !js

package toolcmd

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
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
	var reset, describes bool
	var pictures string
	cmd := &cobra.Command{
		Use:   "set-model <provider> <model>",
		Short: "Say what a model of Kaji's own agent costs, how much it holds and whether it sees pictures",
		Long:  "Say what a model of Kaji's own agent costs and how much context it holds, for a model whose service does not tell. The cost limits of a session hold only for a model whose price is known. Prices are in USD for a million tokens; 0 for both input and output is a free model.\n\nA model that cannot see pictures only learns where they are, unless another model of the service describes them: --describe-pictures chooses it.",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			model, given := strings.TrimSpace(args[1]), cmd.Flags().Changed
			if model == "" {
				return errors.New("the model cannot be empty")
			}
			if !reset && !given("context") && !given("input") && !given("output") && !given("cached") && !given("pictures") && !given("describe-pictures") {
				return errors.New("give --context, --input and --output, --pictures, --describe-pictures or --reset")
			}
			if given("pictures") && !slices.Contains([]string{"yes", "no", "auto"}, pictures) {
				return fmt.Errorf("unknown --pictures %q (use yes, no or auto)", pictures)
			}
			if given("input") != given("output") || given("cached") && !given("input") {
				return errors.New("a price needs both --input and --output")
			}
			return editProvider(args[0], func(info protocol.ServerInfoPayload, p protocol.ProviderSnapshotEntry, conf *protocol.ProviderUserConf) error {
				if !p.IsKajiAgent() {
					return fmt.Errorf("%s knows its models itself", p.Provider)
				}
				if (given("pictures") || given("describe-pictures")) && !info.Features.ModelPictures {
					return errors.New("this daemon is too old for --pictures and --describe-pictures: update it first")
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
				if given("pictures") {
					next.Pictures = nil
					if pictures != "auto" {
						takes := pictures == "yes"
						next.Pictures = &takes
					}
				}
				if given("describe-pictures") {
					conf.Options = maps.Clone(conf.Options)
					if conf.Options == nil {
						conf.Options = make(map[string]any)
					}
					if describes {
						conf.Options[protocol.KajiAgentOptionPictureModel] = model
					} else if conf.Options[protocol.KajiAgentOptionPictureModel] == model {
						delete(conf.Options, protocol.KajiAgentOptionPictureModel)
					}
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
	cmd.Flags().StringVar(&pictures, "pictures", "", "Whether the model sees pictures: yes, no, or auto to leave it to the service")
	cmd.Flags().BoolVar(&describes, "describe-pictures", false, "Have this model describe pictures for the models of the service that cannot see them (--describe-pictures=false to stop it)")
	cmd.Flags().BoolVar(&reset, "reset", false, "Forget what was said of the model before")
	return cmd
}

// modelFactColumns are the context and the prices of a model and whether it sees pictures, with a dash for what is not known.
func modelFactColumns(m protocol.AgentModelDefinition) []string {
	out := []string{"-", "-", "-", "-"}
	if m.ContextWindowMaxTokens > 0 {
		out[0] = strconv.Itoa(m.ContextWindowMaxTokens)
	}
	if m.Price != nil {
		out[1], out[2] = "$"+strconv.FormatFloat(m.Price.Input, 'f', -1, 64), "$"+strconv.FormatFloat(m.Price.Output, 'f', -1, 64)
	}
	if m.Pictures != nil {
		out[3] = map[bool]string{true: "yes", false: "no"}[*m.Pictures]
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
