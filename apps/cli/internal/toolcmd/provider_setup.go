//go:build !js

package toolcmd

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

var kajiAgentAPIs = []string{protocol.KajiAgentAPIChat, protocol.KajiAgentAPIResponses, protocol.KajiAgentAPIAnthropic, protocol.KajiAgentAPIGateway}

// newProviderAnotherCmd adds a provider beside one of the same kind.
func newProviderAnotherCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "add <provider> <name>",
		Short: "Add another local account of Claude Code, Codex, Antigravity, or Grok, or another model service of Kaji's own agent",
		Long: `Add another local subscription account of claude, codex, antigravity, or grok, with a local folder of its own for its sign-in, settings and conversations (credentials stay local and participate in the multi-account pool), or another model service of Kaji's own agent (kaji), with its own URL, key and models:
  kaji provider add claude work
  kaji provider add codex team
  kaji provider add antigravity personal
  kaji provider add grok work
  kaji provider add kaji "At home"
  kaji provider configure kaji-at-home --url http://127.0.0.1:11434/v1`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				res, err := cl.AddProviderAccount(ctx, args[0], args[1])
				if err != nil {
					return err
				}
				cmdutil.PrintDone("added", res.Provider, "Added "+res.Provider)
				return nil
			})
		},
	}
}

// newProviderConfigureCmd shows or changes the service a provider reaches instead of running a program: the model service of Kaji's own agent, or an NSGo Bot. Secrets come from stdin or a prompt that does not echo, and the daemon never sends them back.
func newProviderConfigureCmd() *cobra.Command {
	var service, api, serviceURL, address string
	var key, removeKey, headers, accessCode bool
	cmd := &cobra.Command{
		Use:   "configure <provider>",
		Short: "Show or set the model service of Kaji's own agent (kaji), or the address of an NSGo Bot",
		Long: `Show or set the service behind a provider that needs no program on this host.

Kaji's own agent works with any OpenAI or Anthropic compatible model service, also a local one that needs no key:
  kaji provider configure kaji --service openrouter --key < key.txt
  kaji provider configure kaji --service ollama
  kaji provider configure kaji --url http://127.0.0.1:11434/v1

--headers reads further headers of each request from stdin, one "Name: value" a line, in place of the saved ones. The value ` + protocol.KeptHeaderValue + ` keeps the saved one, and empty input removes all of them:
  kaji provider configure kaji --headers < headers.txt

An NSGo Bot is added with "kaji provider acp add nsgo-bot" first. Its access code is what "nsgo-bot-server connect" prints on the bot's computer:
  kaji provider configure nsgo-bot --address bot.example.com --access-code < code.txt`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			changed := cmd.Flags().Changed
			serviceFlags := changed("service") || changed("api") || changed("url") || key || removeKey || headers
			botFlags := changed("address") || accessCode
			switch {
			case changed("api") && !slices.Contains(kajiAgentAPIs, api):
				return fmt.Errorf("unknown --api %q (use %s)", api, strings.Join(kajiAgentAPIs, ", "))
			case changed("service") && changed("url"):
				return errors.New("pass either --service or --url")
			case key && removeKey:
				return errors.New("pass either --key or --remove-key")
			case key && headers:
				return errors.New("--key and --headers both read stdin, so use one after the other")
			case changed("address") && strings.TrimSpace(address) == "":
				return errors.New("--address cannot be empty")
			}
			var named protocol.ModelService
			if changed("service") {
				var ok bool
				if named, ok = protocol.ModelServiceByID(service); !ok {
					return fmt.Errorf("unknown --service %q (use %s, or --url for another one)", service, strings.Join(modelServiceIDs(), ", "))
				}
			}
			serviceURL = strings.TrimSpace(serviceURL)
			if serviceURL != "" {
				if u, err := url.Parse(serviceURL); err != nil || u.Host == "" || u.Scheme != "http" && u.Scheme != "https" {
					return errors.New("--url must start with http:// or https://")
				}
			}
			return cmdutil.WithClient(5*time.Minute, func(ctx context.Context, cl *client.Client) error {
				p, err := cmdutil.FindProvider(ctx, cl, args[0])
				if err != nil {
					return err
				}
				switch {
				case !p.NeedsNoProgram():
					return fmt.Errorf("%s runs a program of its own and has no service to configure", p.Provider)
				case p.IsKajiAgent() && botFlags:
					return errors.New("--address and --access-code belong to an NSGo Bot; Kaji's own agent takes --service, --api, --url, --key and --headers")
				case p.IsNSGoBot() && serviceFlags:
					return errors.New("--service, --api, --url, --key and --headers belong to Kaji's own agent; an NSGo Bot takes --address and --access-code")
				}
				if !serviceFlags && !botFlags {
					cfg, err := cl.GetDaemonConfig(ctx)
					if err != nil {
						return err
					}
					printProviderService(p, cfg.Providers[p.Provider])
					return nil
				}
				secret := ""
				if key || accessCode {
					name := "the API key"
					if accessCode {
						name = "the access code"
					}
					if secret, err = ReadSecretValue(os.Stdin, os.Stderr, name); err != nil {
						return err
					}
					if secret = strings.TrimSpace(secret); secret == "" {
						return fmt.Errorf("%s is empty", name)
					}
				}
				headerLines := ""
				if headers {
					if !cl.ServerInfo().Features.ModelHeaders {
						return errors.New("this daemon is too old for request headers: update it first")
					}
					if headerLines, err = ReadSecretValue(os.Stdin, os.Stderr, "the request headers"); err != nil {
						return err
					}
					if _, err := protocol.ParseHeaderLines(headerLines); err != nil {
						return err
					}
				}
				// Read after the prompt, so a change made in the app meanwhile is kept.
				cfg, err := cl.GetDaemonConfig(ctx)
				if err != nil {
					return err
				}
				conf := cfg.Providers[p.Provider]
				before := conf.Options
				conf.Options = maps.Clone(conf.Options)
				if conf.Options == nil {
					conf.Options = make(map[string]any)
				}
				if changed("service") {
					conf.Options[protocol.KajiAgentOptionAPI] = named.API
					delete(conf.Options, protocol.KajiAgentOptionBaseURL)
					if named.BaseURL != "" {
						conf.Options[protocol.KajiAgentOptionBaseURL] = named.BaseURL
					}
				}
				if changed("api") {
					conf.Options[protocol.KajiAgentOptionAPI] = api
				}
				if changed("url") {
					delete(conf.Options, protocol.KajiAgentOptionBaseURL)
					if serviceURL != "" {
						conf.Options[protocol.KajiAgentOptionBaseURL] = serviceURL
					}
				}
				if changed("address") {
					conf.Options[protocol.NSGoBotOptionAddress] = strings.TrimSpace(address)
				}
				movedService := p.IsKajiAgent() && protocol.KajiAgentServiceOrigin(before) != protocol.KajiAgentServiceOrigin(conf.Options)
				switch {
				case accessCode:
					conf.Env = map[string]string{protocol.NSGoBotAccessEnv: secret}
				case key || removeKey || movedService:
					// The saved key belongs to the service it was entered for, so another service does not get it.
					conf.Env = map[string]string{protocol.KajiAgentAPIKeyEnv: secret}
				}
				if headers {
					if conf.Env == nil {
						conf.Env = make(map[string]string)
					}
					conf.Env[protocol.KajiAgentHeadersEnv] = headerLines
				}
				if cfg.Providers == nil {
					cfg.Providers = make(map[string]protocol.ProviderUserConf)
				}
				cfg.Providers[p.Provider] = conf
				if cfg, err = cl.SetDaemonConfig(ctx, cfg); err != nil {
					return err
				}
				if movedService && !key && !removeKey && conf.HasSecret {
					fmt.Fprintln(os.Stderr, "The service changed, so a saved API key was removed; pass --key if the new one needs a key.")
				}
				if movedService && !headers && len(conf.HeaderNames) > 0 {
					fmt.Fprintln(os.Stderr, "The service changed, so the saved request headers were removed; pass --headers if the new one needs them.")
				}
				if p.IsKajiAgent() && secret == "" && (removeKey || movedService) && providerOption(conf.Options, protocol.KajiAgentOptionBaseURL) == "" {
					// Neither a key nor a URL is left, so there is no service to ask.
					if p, err = cmdutil.FindProvider(ctx, cl, p.Provider); err != nil {
						return err
					}
					printProviderService(p, cfg.Providers[p.Provider])
					return nil
				}
				if p, err = cl.RefreshProvider(ctx, p.Provider); err != nil {
					return fmt.Errorf("saved, but the service does not answer: %w", err)
				}
				printProviderService(p, cfg.Providers[p.Provider])
				return nil
			})
		},
	}
	f := cmd.Flags()
	f.StringVar(&service, "service", "", "Model service by name: "+strings.Join(modelServiceIDs(), ", "))
	f.StringVar(&api, "api", "", "Protocol of the model service: "+strings.Join(kajiAgentAPIs, ", ")+" (gateway picks it by model name)")
	f.StringVar(&serviceURL, "url", "", "Base URL of the model service (empty: the vendor's own)")
	f.BoolVar(&key, "key", false, "Read the API key from stdin or a prompt that does not echo")
	f.BoolVar(&removeKey, "remove-key", false, "Forget the saved API key")
	f.BoolVar(&headers, "headers", false, "Read the request headers from stdin, one 'Name: value' a line, in place of the saved ones")
	f.StringVar(&address, "address", "", "Host name or IP address of the NSGo Bot")
	f.BoolVar(&accessCode, "access-code", false, "Read the NSGo Bot's access code from stdin or a prompt that does not echo")
	return cmd
}

func modelServiceIDs() []string {
	ids := make([]string, len(protocol.ModelServices))
	for i, s := range protocol.ModelServices {
		ids[i] = s.ID
	}
	return ids
}

func providerOption(options map[string]any, name string) string {
	value, _ := options[name].(string)
	return strings.TrimSpace(value)
}

func printProviderService(p protocol.ProviderSnapshotEntry, conf protocol.ProviderUserConf) {
	out := map[string]any{"provider": p.Provider, "status": p.Status, "models": len(p.Models)}
	if msg := cmdutil.FirstNonEmpty(p.Error, p.CatalogError); msg != "" {
		out["error"] = msg
	}
	line := "address " + cmdutil.OrDash(providerOption(conf.Options, protocol.NSGoBotOptionAddress))
	if p.IsNSGoBot() {
		out["address"] = providerOption(conf.Options, protocol.NSGoBotOptionAddress)
	} else {
		api := cmdutil.FirstNonEmpty(providerOption(conf.Options, protocol.KajiAgentOptionAPI), protocol.KajiAgentAPIChat)
		service := cmdutil.FirstNonEmpty(providerOption(conf.Options, protocol.KajiAgentOptionBaseURL), protocol.KajiAgentServiceOrigin(conf.Options))
		out["api"], out["url"] = api, service
		line = api + " at " + service
		if len(conf.HeaderNames) > 0 {
			out["headers"] = conf.HeaderNames
			line += " with " + strings.Join(conf.HeaderNames, ", ")
		}
	}
	cmdutil.PrintOutput(out, func() {
		fmt.Printf("%s: %s, %s, %d models\n", p.Provider, p.Status, line, len(p.Models))
		if msg, ok := out["error"]; ok {
			fmt.Printf("  %s\n", msg)
		}
	})
}

var verifyReasons = map[string]string{
	protocol.VerifyUnavailable: "it is unknown, switched off, not installed or not set up",
	protocol.VerifyModel:       "it does not offer that model",
	protocol.VerifyTimeout:     "it did not answer in time",
	protocol.VerifyFailed:      "the check failed; it may be signed out or its service unreachable",
	protocol.VerifyUnexpected:  "it answered something else than asked for",
	protocol.VerifySignIn:      "it is not signed in, or its key was refused",
	protocol.VerifyNoCredit:    "its account has no credit left",
	protocol.VerifyLimit:       "its account reached its usage limit",
}

func newProviderVerifyCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "verify <provider>[/model]",
		Short: "Check that a provider really answers, with one short prompt that counts toward its usage",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			provider, model := cmdutil.SplitProviderModel(args[0])
			return cmdutil.WithClient(75*time.Second, func(ctx context.Context, cl *client.Client) error {
				if _, err := cmdutil.FindProvider(ctx, cl, provider); err != nil {
					return err
				}
				if provider == "demo" {
					return errors.New("demo is Kaji's built-in demo agent, which has no service to check")
				}
				res, err := cl.VerifyProvider(ctx, provider, model)
				if err != nil {
					return err
				}
				if !res.Connected {
					return fmt.Errorf("%s is not usable: %s", args[0], cmdutil.FirstNonEmpty(verifyReasons[res.Reason], res.Reason))
				}
				cmdutil.PrintOutput(map[string]any{"provider": provider, "model": model, "connected": true}, func() { fmt.Printf("%s answers\n", args[0]) })
				return nil
			})
		},
	}
}
