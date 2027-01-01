//go:build !js

package daemoncmd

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

// newDaemonComputerAppsCmd lists the apps that every session may use on the daemon's computer, or takes one off the list.
func newDaemonComputerAppsCmd() *cobra.Command {
	var forget string
	cmd := &cobra.Command{
		Use:   "computer-apps",
		Short: "List the apps that sessions may use on this computer without asking, or take one back",
		Long:  "List the apps that sessions may use on this computer without asking, or take one back.\n\nSessions ask for each app while `computer_use_asks` is on: kaji daemon config set computer_use_asks true",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			forgetting := cmd.Flags().Changed("forget")
			if forgetting {
				forget = strings.TrimSpace(forget)
				if forget == "" {
					return errors.New("--forget needs an app ID")
				}
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return fmt.Errorf("daemon unreachable (%w)", err)
			}
			defer cl.Close()
			var st protocol.RemoteDesktopStatus
			if forgetting {
				st, err = cl.ForgetComputerApp(ctx, forget)
			} else {
				st, err = cl.RemoteDesktopStatus(ctx)
			}
			if err != nil {
				return err
			}
			cfg, err := cl.GetDaemonConfig(ctx)
			if err != nil {
				return err
			}
			apps := append([]protocol.ComputerApp{}, st.Apps...)
			cmdutil.PrintOutput(map[string]any{"asks": cfg.ComputerUseAsks, "apps": apps}, func() {
				if !cfg.ComputerUseAsks {
					fmt.Fprintln(os.Stderr, "Sessions do not ask before they use an app (computer_use_asks is off).")
				}
				if len(apps) == 0 {
					fmt.Println("No apps.")
				}
				for _, a := range apps {
					fmt.Printf("%s\t%s\n", a.ID, a.Name)
				}
			})
			return nil
		},
	}
	cmd.Flags().StringVar(&forget, "forget", "", "ID of an app that sessions have to ask for again")
	return cmd
}
