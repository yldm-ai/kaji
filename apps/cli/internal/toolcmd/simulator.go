//go:build !js

package toolcmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// simulatorTimeout is a little longer than the daemon waits for a simulator.
	simulatorTimeout = 5 * time.Minute
	simulatorCheck   = time.Second
)

// NewSimulatorCmd starts and shuts down the simulators and emulators of the daemon's computer.
func NewSimulatorCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "simulator",
		Short: "Start, operate and shut down iOS simulators and Android emulators",
		Long:  "Start, operate and shut down the iOS simulators and Android emulators installed on the daemon's computer. A running one is a display of its remote desktop, which has to be turned on.",
	}
	var foreign bool
	stop := newSimulatorSetCmd("stop <simulator>", "Shut a simulator down", false, &foreign)
	stop.Flags().BoolVar(&foreign, "foreign", false, "Also shut down one that Kaji did not start and that something else may be using")
	cmd.AddCommand(&cobra.Command{
		Use:     "ls",
		Aliases: []string{"list"},
		Short:   "List the installed simulators",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				list, err := listSimulators(ctx, cl)
				if err != nil {
					return err
				}
				ids := make([]string, len(list))
				for i, sim := range list {
					ids[i] = sim.ID
				}
				cmdutil.PrintOutputIDs(list, ids, func() { printSimulators(list) })
				return nil
			})
		},
	}, newSimulatorSetCmd("start <simulator>", "Start a simulator and wait until it runs", true, new(bool)), stop, newSimulatorPressCmd(), newSimulatorScreenshotCmd())
	return cmd
}

var simulatorButtons = []string{protocol.RemoteDeviceTurn, protocol.RemoteDeviceVolumeUp, protocol.RemoteDeviceVolumeDown}

func newSimulatorPressCmd() *cobra.Command {
	return &cobra.Command{
		Use:       "press <simulator> <button>",
		Short:     "Press a button of a running simulator",
		Long:      "Press a button of a running simulator: " + strings.Join(simulatorButtons, ", ") + ". \"turn\" turns it to the left by a quarter.",
		Example:   "  kaji simulator press \"iPhone 18\" turn",
		Args:      cobra.ExactArgs(2),
		ValidArgs: simulatorButtons,
		RunE: func(cmd *cobra.Command, args []string) error {
			if !slices.Contains(simulatorButtons, args[1]) {
				return fmt.Errorf("a simulator has no button %q; it has %s", args[1], strings.Join(simulatorButtons, ", "))
			}
			return withRunningSimulator(args[0], func(ctx context.Context, cl *client.Client, sim protocol.RemoteSimulator) error {
				if err := cl.PressRemoteDevice(ctx, sim.DisplayID, args[1]); err != nil {
					return err
				}
				cmdutil.PrintOutputIDs(map[string]string{"id": sim.ID, "button": args[1]}, []string{sim.ID}, func() { fmt.Printf("Pressed %s of %s\n", args[1], sim.Name) })
				return nil
			})
		},
	}
}

func newSimulatorScreenshotCmd() *cobra.Command {
	var out string
	cmd := &cobra.Command{
		Use:   "screenshot <simulator>",
		Short: "Save a picture of a running simulator's screen",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withRunningSimulator(args[0], func(ctx context.Context, cl *client.Client, sim protocol.RemoteSimulator) error {
				shot, err := cl.RemoteDeviceShot(ctx, sim.DisplayID)
				if err != nil {
					return err
				}
				path := out
				if path == "" {
					path = shot.FileName(sim.Name, time.Now())
				}
				if err := os.WriteFile(path, shot.Data, 0o644); err != nil {
					return err
				}
				cmdutil.PrintOutputIDs(map[string]string{"id": sim.ID, "file": path, "mimeType": shot.MIMEType}, []string{path}, func() { fmt.Println(path) })
				return nil
			})
		},
	}
	cmd.Flags().StringVar(&out, "save", "", "The file to write (default: the simulator's name and the time)")
	return cmd
}

// withRunningSimulator calls do with the simulator that is given by its ID or name and has a picture.
func withRunningSimulator(given string, do func(context.Context, *client.Client, protocol.RemoteSimulator) error) error {
	return cmdutil.WithClient(time.Minute, func(ctx context.Context, cl *client.Client) error {
		list, err := listSimulators(ctx, cl)
		if err != nil {
			return err
		}
		if !cl.ServerInfo().Features.RemoteDeviceButtons {
			return errors.New("this daemon is too old to operate simulators; update it first")
		}
		sim, err := findSimulator(list, given)
		if err != nil {
			return err
		}
		if sim.State != protocol.RemoteSimulatorOn || sim.DisplayID == 0 {
			return fmt.Errorf("%s is %s; run kaji simulator start first", sim.Name, sim.State)
		}
		return do(ctx, cl, sim)
	})
}

func newSimulatorSetCmd(use, short string, on bool, foreign *bool) *cobra.Command {
	return &cobra.Command{
		Use:   use,
		Short: short,
		Long:  short + ". It is named by its ID or, when no other has it, by its name.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(simulatorTimeout, func(ctx context.Context, cl *client.Client) error {
				list, err := listSimulators(ctx, cl)
				if err != nil {
					return err
				}
				sim, err := findSimulator(list, args[0])
				if err != nil {
					return err
				}
				if !on && sim.State == protocol.RemoteSimulatorOn && !sim.Started && !*foreign {
					return fmt.Errorf("%s was not started by Kaji and may be in use; add --foreign to shut it down", sim.Name)
				}
				list, err = cl.SetRemoteSimulator(ctx, protocol.RemoteSimulatorSetRequest{ID: sim.ID, On: on, Foreign: *foreign})
				if err != nil {
					return err
				}
				if sim, err = waitForSimulator(ctx, cl, list, sim, on); err != nil {
					return err
				}
				cmdutil.PrintOutputIDs(sim, []string{sim.ID}, func() { fmt.Printf("%s is %s\n", sim.Name, sim.State) })
				return nil
			})
		},
	}
}

func listSimulators(ctx context.Context, cl *client.Client) ([]protocol.RemoteSimulator, error) {
	if !cl.ServerInfo().Features.RemoteSimulators {
		return nil, errors.New("this daemon is too old to start simulators; update it first")
	}
	return cl.RemoteSimulators(ctx)
}

func findSimulator(list []protocol.RemoteSimulator, given string) (protocol.RemoteSimulator, error) {
	var named []protocol.RemoteSimulator
	for _, sim := range list {
		if sim.ID == given {
			return sim, nil
		}
		if strings.EqualFold(sim.Name, given) {
			named = append(named, sim)
		}
	}
	switch len(named) {
	case 0:
		return protocol.RemoteSimulator{}, fmt.Errorf("no simulator %q; see kaji simulator ls", given)
	case 1:
		return named[0], nil
	}
	return protocol.RemoteSimulator{}, fmt.Errorf("%d simulators are called %q; give the ID from kaji simulator ls", len(named), given)
}

// waitForSimulator asks for the list until sim is on or off, as wanted.
func waitForSimulator(ctx context.Context, cl *client.Client, list []protocol.RemoteSimulator, sim protocol.RemoteSimulator, on bool) (protocol.RemoteSimulator, error) {
	want := protocol.RemoteSimulatorOff
	if on {
		want = protocol.RemoteSimulatorOn
	}
	for {
		now, err := findSimulator(list, sim.ID)
		switch {
		case err != nil:
			return sim, err
		case now.State == want:
			return now, nil
		case now.State != protocol.RemoteSimulatorStarting && now.State != protocol.RemoteSimulatorStopping:
			if now.Failed != "" {
				return now, fmt.Errorf("%s: %s", now.Name, now.Failed)
			}
			return now, fmt.Errorf("%s is %s", now.Name, now.State)
		}
		select {
		case <-ctx.Done():
			return now, fmt.Errorf("%s is still %s", now.Name, now.State)
		case <-time.After(simulatorCheck):
		}
		if list, err = cl.RemoteSimulators(ctx); err != nil {
			return now, err
		}
	}
}

func printSimulators(list []protocol.RemoteSimulator) {
	tw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	if !cmdutil.FlagNoHeaders {
		fmt.Fprintln(tw, "ID\tNAME\tSYSTEM\tSTATE")
	}
	for _, sim := range list {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", sim.ID, sim.Name, sim.System, sim.State)
	}
	_ = tw.Flush()
}
