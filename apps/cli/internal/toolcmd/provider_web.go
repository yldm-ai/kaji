//go:build !js

package toolcmd

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const noSearch = "none"

var searchServices = []string{noSearch, protocol.KajiAgentSearchBrave, protocol.KajiAgentSearchTavily, protocol.KajiAgentSearchSearXNG}

func newProviderWebCmd() *cobra.Command {
	var search, address string
	var key, localPages bool
	cmd := &cobra.Command{
		Use:   "web <provider>",
		Short: "Show or set what Kaji's own agent may do on the web",
		Long: `Show or set what Kaji's own agent may do on the web. It reads public pages by itself, and searches with a service that you set up.

  kaji provider web kaji --search brave --key < key.txt
  kaji provider web kaji --search searxng --search-url https://search.example.com
  kaji provider web kaji --local-pages`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			changed := cmd.Flags().Changed
			address = strings.TrimRight(strings.TrimSpace(address), "/")
			switch {
			case changed("search") && !slices.Contains(searchServices, search):
				return fmt.Errorf("unknown --search %q (use %s)", search, strings.Join(searchServices, ", "))
			case changed("search-url") && search != protocol.KajiAgentSearchSearXNG:
				return errors.New("--search-url belongs to --search searxng")
			case search == protocol.KajiAgentSearchSearXNG && !changed("search-url"):
				return errors.New("--search searxng needs --search-url")
			case key && search != protocol.KajiAgentSearchBrave && search != protocol.KajiAgentSearchTavily:
				return errors.New("--key belongs to --search brave or tavily")
			}
			if address != "" {
				if u, err := url.Parse(address); err != nil || u.Host == "" || u.Scheme != "http" && u.Scheme != "https" {
					return errors.New("--search-url must start with http:// or https://")
				}
			}
			if !changed("search") && !changed("local-pages") {
				return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
					p, err := cmdutil.FindProvider(ctx, cl, args[0])
					if err != nil {
						return err
					}
					if !p.IsKajiAgent() {
						return fmt.Errorf("%s has web tools of its own", p.Provider)
					}
					cfg, err := cl.GetDaemonConfig(ctx)
					if err != nil {
						return err
					}
					printProviderWeb(p.Provider, cfg.Providers[p.Provider])
					return nil
				})
			}
			secret := ""
			if key {
				var err error
				if secret, err = ReadSecretValue(os.Stdin, os.Stderr, "the API key"); err != nil {
					return err
				}
				if secret = strings.TrimSpace(secret); secret == "" {
					return errors.New("the API key is empty")
				}
			}
			var saved protocol.ProviderUserConf
			return editProvider(args[0], func(info protocol.ServerInfoPayload, p protocol.ProviderSnapshotEntry, conf *protocol.ProviderUserConf) error {
				if !p.IsKajiAgent() {
					return fmt.Errorf("%s has web tools of its own", p.Provider)
				}
				if !info.Features.AgentWeb {
					return errors.New("this daemon is too old for the web tools: update it first")
				}
				before, beforeAddress := protocol.KajiAgentSearch(conf.Options)
				service, at := before, beforeAddress
				if changed("search") {
					service, at = search, address
					if search == noSearch {
						service = ""
					}
				}
				if (service == protocol.KajiAgentSearchBrave || service == protocol.KajiAgentSearchTavily) && !key && (service != before || !conf.HasSearchKey) {
					return fmt.Errorf("--search %s needs --key", service)
				}
				local, _ := conf.Options[protocol.KajiAgentOptionLocalPages].(bool)
				if changed("local-pages") {
					local = localPages
				}
				conf.Options = protocol.SetKajiAgentWeb(conf.Options, service, at, local)
				if key {
					conf.Env = map[string]string{protocol.KajiAgentSearchKeyEnv: secret}
				}
				saved = *conf
				return nil
			}, func(provider string) { printProviderWeb(provider, saved) })
		},
	}
	f := cmd.Flags()
	f.StringVar(&search, "search", "", "Service to search the web with: "+strings.Join(searchServices, ", "))
	f.StringVar(&address, "search-url", "", "Address of your own SearXNG, which must offer the json format")
	f.BoolVar(&key, "key", false, "Read the API key of the search service from stdin or a prompt that does not echo")
	f.BoolVar(&localPages, "local-pages", false, "Let the agent read pages on the host and its local network (--local-pages=false to stop it)")
	return cmd
}

func printProviderWeb(provider string, conf protocol.ProviderUserConf) {
	service, address := protocol.KajiAgentSearch(conf.Options)
	local, _ := conf.Options[protocol.KajiAgentOptionLocalPages].(bool)
	out := map[string]any{"provider": provider, "search": cmdutil.FirstNonEmpty(service, noSearch), "localPages": local}
	line := cmdutil.FirstNonEmpty(service, noSearch)
	if address != "" {
		out["searchUrl"] = address
		line += " at " + address
	}
	pages := "public pages only"
	if local {
		pages = "public pages and those of the host's network"
	}
	cmdutil.PrintOutput(out, func() { fmt.Printf("%s: search %s, reads %s\n", provider, line, pages) })
}
