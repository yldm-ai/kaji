//go:build !js

package toolcmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func newPluginFindCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "find [text]",
		Aliases: []string{"search"},
		Short:   "Show the plugin directory, or the plugins in it whose name or description has the text",
		Long:    "Show the plugin directory, a list in Kaji's repository. The daemon reads it from GitHub and sends nothing about you or the text. Install a plugin with kaji plugin install <id>.",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withPluginClient(20*time.Second, func(ctx context.Context, cl *client.Client) error {
				list, err := pluginDirectory(ctx, cl)
				if err != nil {
					return err
				}
				found, ids := []protocol.PluginCatalogEntry{}, []string{}
				for _, e := range list.Entries {
					if len(args) == 0 || strings.Contains(strings.ToLower(e.ID+" "+e.Name+" "+e.Description), strings.ToLower(args[0])) {
						found, ids = append(found, e), append(ids, e.ID)
					}
				}
				if list.Offline {
					fmt.Fprintln(os.Stderr, "GitHub was not reached: this is the list that came with the daemon")
				}
				cmdutil.PrintOutputIDs(found, ids, func() {
					if len(found) == 0 {
						fmt.Println("No plugin found")
						return
					}
					rows := make([][]string, len(found))
					for i, e := range found {
						rows[i] = []string{e.ID, e.Author, cmdutil.OneLine(e.Description, 80), e.Website}
					}
					cmdutil.PrintTable([]string{"ID", "AUTHOR", "DESCRIPTION", "CODE"}, rows)
				})
				return nil
			})
		},
	}
}

func pluginDirectory(ctx context.Context, cl *client.Client) (protocol.PluginCatalog, error) {
	if !cl.ServerInfo().Features.PluginCatalog {
		return protocol.PluginCatalog{}, errors.New("this daemon has no plugin directory: update it")
	}
	return cl.PluginCatalog(ctx)
}

// namesListedPlugin reports whether a source can only be an ID of the directory: a bare name that is no folder here.
func namesListedPlugin(source string) bool {
	if source == "" || strings.ContainsAny(source, `/\:`) || strings.HasPrefix(source, ".") || strings.HasPrefix(source, "~") {
		return false
	}
	_, err := os.Stat(source)
	return errors.Is(err, os.ErrNotExist)
}

func listedPlugin(ctx context.Context, cl *client.Client, id string) (protocol.PluginCatalogEntry, error) {
	list, err := pluginDirectory(ctx, cl)
	if err != nil {
		return protocol.PluginCatalogEntry{}, err
	}
	for _, e := range list.Entries {
		if e.ID == id {
			return e, nil
		}
	}
	return protocol.PluginCatalogEntry{}, fmt.Errorf("%q is neither a folder here nor a plugin of the directory; kaji plugin find shows what there is", id)
}
