//go:build !js

package daemoncmd

import (
	"fmt"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/daemon/release/phoneui"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// newDaemonPhoneUICmd publishes the user interface that phones take from this computer.
func newDaemonPhoneUICmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "phone-ui",
		Short: "Show, publish or withdraw the user interface that phones take from this computer",
		Long:  "Show, publish or withdraw the user interface that phones take from this computer. A phone that has \"Interface from this computer\" on in its settings downloads it and shows it in place of the one it was installed with, so a change needs no new version of the app. Phones that are connected hear of it at once.\n\nmake phone-ui builds and publishes the one of a checkout.",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			store, err := phoneUIStore("daemon phone-ui")
			if err != nil {
				return err
			}
			ui, err := store.Current()
			if err != nil {
				return err
			}
			printPhoneUI(ui)
			return nil
		},
	}
	cmd.AddCommand(&cobra.Command{
		Use:   "publish <folder>",
		Short: "Hand out a build of the phone's app for the web (nsgo build -target web)",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			store, err := phoneUIStore("daemon phone-ui publish")
			if err != nil {
				return err
			}
			ui, err := store.Publish(args[0])
			if err != nil {
				return err
			}
			printPhoneUI(ui)
			return nil
		},
	}, &cobra.Command{
		Use:   "withdraw",
		Short: "Have phones show the user interface they were installed with again",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			store, err := phoneUIStore("daemon phone-ui withdraw")
			if err != nil {
				return err
			}
			if err := store.Withdraw(); err != nil {
				return err
			}
			printPhoneUI(protocol.PhoneUI{})
			return nil
		},
	})
	return cmd
}

func phoneUIStore(command string) (*phoneui.Store, error) {
	mgr, err := OpenLocalConfig(command)
	if err != nil {
		return nil, err
	}
	return phoneui.New(mgr.HomeDir()), nil
}

func printPhoneUI(ui protocol.PhoneUI) {
	size := int64(0)
	for _, f := range ui.Files {
		size += f.Size
	}
	cmdutil.PrintOutput(map[string]any{"revision": ui.Revision, "version": ui.Version, "bytes": size}, func() {
		if ui.Revision == "" {
			fmt.Println("none: phones show the user interface they were installed with")
			return
		}
		fmt.Printf("%s (app %s, %.1f MB)\n", ui.Revision, ui.Version, float64(size)/1e6)
	})
}
