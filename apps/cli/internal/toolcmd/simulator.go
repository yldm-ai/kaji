//go:build !js

package toolcmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// simulatorTimeout is a little longer than the daemon waits for a simulator.
	simulatorTimeout = 5 * time.Minute
	// installTimeout is a little longer than the daemon waits for adb install.
	installTimeout = 3 * time.Minute
	simulatorCheck = time.Second
	// maxInlineAPKBytes caps inline APK bytes uploaded over the RPC socket; larger local files use APKPath.
	maxInlineAPKBytes = 10 << 20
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
	}, newSimulatorSetCmd("start <simulator>", "Start a simulator and wait until it runs", true, new(bool)), stop, newSimulatorPressCmd(), newSimulatorScreenshotCmd(), newSimulatorInstallCmd(), newSimulatorLogcatCmd())
	return cmd
}

func newSimulatorPressCmd() *cobra.Command {
	return &cobra.Command{
		Use:       "press <simulator> <button>",
		Short:     "Press a button of a running simulator",
		Long:      "Press a button of a running simulator: " + strings.Join(protocol.RemoteDeviceButtons, ", ") + ". \"turn\" turns it to the left by a quarter, and \"power\" turns its screen off or on. Only Android has \"back\" and \"recents\", only iOS \"shake\".",
		Example:   "  kaji simulator press \"iPhone 18\" turn",
		Args:      cobra.ExactArgs(2),
		ValidArgs: protocol.RemoteDeviceButtons,
		RunE: func(cmd *cobra.Command, args []string) error {
			if !slices.Contains(protocol.RemoteDeviceButtons, args[1]) {
				return fmt.Errorf("there is no button %q, only %s", args[1], strings.Join(protocol.RemoteDeviceButtons, ", "))
			}
			return withRunningSimulator(time.Minute, args[0], func(ctx context.Context, cl *client.Client, sim protocol.RemoteSimulator) error {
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
			return withRunningSimulator(time.Minute, args[0], func(ctx context.Context, cl *client.Client, sim protocol.RemoteSimulator) error {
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

func newSimulatorInstallCmd() *cobra.Command {
	var replace bool
	cmd := &cobra.Command{
		Use:     "install <simulator> <apk>",
		Short:   "Install a debuggable APK on a running Android device or Tinydroid",
		Example: "  kaji simulator install Tinydroid ./app-debug.apk",
		Args:    cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			apkPath := args[1]
			info, err := os.Stat(apkPath)
			if err != nil {
				return err
			}
			if info.IsDir() {
				return fmt.Errorf("%q is a directory, not an APK file", apkPath)
			}
			absPath, err := filepath.Abs(apkPath)
			if err != nil {
				absPath = apkPath
			}
			var payload []byte
			if info.Size() <= maxInlineAPKBytes {
				payload, err = os.ReadFile(absPath)
				if err != nil {
					return err
				}
			} else if cmdutil.TargetsRemoteHost() {
				return fmt.Errorf("%s has %d MB, and only an APK of up to %d MB can be sent to another computer; copy it there and install it on that computer", filepath.Base(absPath), (info.Size()+1<<20-1)>>20, maxInlineAPKBytes>>20)
			}
			return withRunningSimulator(installTimeout, args[0], func(ctx context.Context, cl *client.Client, sim protocol.RemoteSimulator) error {
				if !cl.ServerInfo().Features.RemoteDeviceADB {
					return errors.New("this daemon is too old for adb install; update it first")
				}
				req := protocol.RemoteDeviceInstallRequest{
					DisplayID: sim.DisplayID,
					FileName:  filepath.Base(absPath),
					Replace:   replace,
				}
				if len(payload) > 0 {
					req.APKData = payload
				} else {
					req.APKPath = absPath
				}
				resp, err := cl.InstallRemoteDeviceAPK(ctx, req)
				if err != nil {
					return err
				}
				cmdutil.PrintOutputIDs(map[string]string{"id": sim.ID, "file": req.FileName, "output": resp.Output}, []string{sim.ID}, func() {
					if resp.Output != "" {
						fmt.Println(resp.Output)
					} else {
						fmt.Printf("Installed %s on %s\n", req.FileName, sim.Name)
					}
				})
				return nil
			})
		},
	}
	cmd.Flags().BoolVarP(&replace, "replace", "r", true, "Replace an existing app (-r)")
	return cmd
}

func newSimulatorLogcatCmd() *cobra.Command {
	var (
		pkg    string
		lines  int
		filter string
		clear  bool
	)
	cmd := &cobra.Command{
		Use:     "logcat <simulator>",
		Short:   "Read or clear adb logcat for a running Android device or Tinydroid",
		Example: "  kaji simulator logcat Tinydroid --package com.example.debug --lines 100",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withRunningSimulator(time.Minute, args[0], func(ctx context.Context, cl *client.Client, sim protocol.RemoteSimulator) error {
				if !cl.ServerInfo().Features.RemoteDeviceADB {
					return errors.New("this daemon is too old for adb logcat; update it first")
				}
				resp, err := cl.RemoteDeviceLogcat(ctx, protocol.RemoteDeviceLogcatRequest{
					DisplayID: sim.DisplayID,
					Package:   pkg,
					Lines:     lines,
					Filter:    filter,
					Clear:     clear,
				})
				if err != nil {
					return err
				}
				cmdutil.PrintOutputIDs(map[string]string{"id": sim.ID, "output": resp.Output}, []string{sim.ID}, func() {
					if clear {
						fmt.Printf("Cleared logcat on %s\n", sim.Name)
					} else if resp.Output != "" {
						fmt.Println(resp.Output)
					}
				})
				return nil
			})
		},
	}
	cmd.Flags().StringVarP(&pkg, "package", "p", "", "Filter logs to a running debuggable app package")
	cmd.Flags().IntVarP(&lines, "lines", "n", 200, "Number of recent log lines to return (1-2000)")
	cmd.Flags().StringVarP(&filter, "filter", "f", "", "Optional logcat filter specs (e.g. \"MyTag:D *:S\")")
	cmd.Flags().BoolVarP(&clear, "clear", "c", false, "Clear the device logcat buffer instead of reading")
	return cmd
}

// withRunningSimulator calls do with the simulator that is given by its ID or name and has a picture.
func withRunningSimulator(timeout time.Duration, given string, do func(context.Context, *client.Client, protocol.RemoteSimulator) error) error {
	return cmdutil.WithClient(timeout, func(ctx context.Context, cl *client.Client) error {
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
		if sim.State == protocol.RemoteSimulatorUnsupported && sim.Reason != "" {
			return errors.New(sim.Reason)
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
				if sim.State == protocol.RemoteSimulatorUnsupported && sim.Reason != "" {
					return errors.New(sim.Reason)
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
	hasDetail := false
	for _, sim := range list {
		if simulatorDetail(sim) != "" {
			hasDetail = true
			break
		}
	}
	rows := make([][]string, len(list))
	if hasDetail {
		for i, sim := range list {
			rows[i] = []string{sim.ID, sim.Name, sim.System, sim.State, simulatorDetail(sim)}
		}
		cmdutil.PrintTable([]string{"ID", "NAME", "SYSTEM", "STATE", "DETAIL"}, rows)
		return
	}
	for i, sim := range list {
		rows[i] = []string{sim.ID, sim.Name, sim.System, sim.State}
	}
	cmdutil.PrintList([]string{"ID", "NAME", "SYSTEM", "STATE"}, rows, "No simulators.")
}

func simulatorDetail(sim protocol.RemoteSimulator) string {
	if sim.State == protocol.RemoteSimulatorUnsupported && sim.Reason != "" {
		return sim.Reason
	}
	var parts []string
	if sim.WebURL != "" {
		parts = append(parts, "web: "+sim.WebURL)
	}
	if sim.ADBAddr != "" {
		parts = append(parts, "adb: "+sim.ADBAddr)
	}
	if sim.Failed != "" {
		parts = append(parts, sim.Failed)
	}
	return strings.Join(parts, " · ")
}
