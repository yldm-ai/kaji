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
		Long:  "Show, publish or withdraw the user interface that phones take from this computer. A phone that has \"Interface from this computer\" on in its settings downloads it and shows it in place of the one it was installed with, so a change needs no new version of the app. Phones that are connected hear of it at once.\n\n`kaji daemon phone-ui on` has the phones offer it by themselves, and `off` takes it from all of them. While it is on, `kaji rollout` publishes that of each release here. The other computers of a fleet hand out what the control computer has, so it is set there.\n\nmake phone-ui builds and publishes the one of a checkout.",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			store, err := phoneUIStore("daemon phone-ui")
			if err != nil {
				return err
			}
			return printPhoneUI(store)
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
			if _, err := store.Publish(args[0]); err != nil {
				return err
			}
			return printPhoneUI(store)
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
			return printPhoneUI(store)
		},
	}, phonesCmd(protocol.PhoneUIOn, "Have phones offer the user interface of this computer by themselves, and publish that of each release"),
		phonesCmd(protocol.PhoneUIOff, "Have all phones show the user interface they were installed with"))
	return cmd
}

func phonesCmd(phones, short string) *cobra.Command {
	return &cobra.Command{Use: phones, Short: short, Args: cobra.NoArgs, RunE: func(*cobra.Command, []string) error {
		store, err := phoneUIStore("daemon phone-ui " + phones)
		if err != nil {
			return err
		}
		if err := store.SetPhones(phones); err != nil {
			return err
		}
		return printPhoneUI(store)
	}}
}

func phoneUIStore(command string) (*phoneui.Store, error) {
	mgr, err := OpenLocalConfig(command)
	if err != nil {
		return nil, err
	}
	return phoneui.New(mgr.HomeDir()), nil
}

func printPhoneUI(store *phoneui.Store) error {
	ui, err := store.Current()
	if err != nil {
		return err
	}
	phones, err := store.Phones()
	if err != nil {
		return err
	}
	size := int64(0)
	for _, f := range ui.Files {
		size += f.Size
	}
	cmdutil.PrintOutput(map[string]any{"revision": ui.Revision, "version": ui.Version, "bytes": size, "phones": phones}, func() {
		switch {
		case phones == protocol.PhoneUIOff:
			fmt.Println("off: phones show the user interface they were installed with")
			return
		case ui.Revision == "" && phones == protocol.PhoneUIOn:
			fmt.Println("on, with nothing published here: phones get what the control computer hands out, and without that show the one they were installed with")
			return
		case ui.Revision == "":
			fmt.Println("nothing published here: phones get what the control computer hands out, and without that show the one they were installed with")
			return
		}
		fmt.Printf("%s (app %s, %.1f MB)\n", ui.Revision, ui.Version, float64(size)/1e6)
		if phones == protocol.PhoneUIOn {
			fmt.Println("on: phones offer it by themselves")
		} else {
			fmt.Println("phones show it once it is turned on in their settings; `kaji daemon phone-ui on` has them offer it by themselves")
		}
	})
	return nil
}
