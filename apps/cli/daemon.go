//go:build !js

package main

import (
	"errors"
	"fmt"
	"os"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/apps/cli/internal/daemoncmd"
	"github.com/yldm-ai/kaji/apps/cli/internal/toolcmd"
	"github.com/yldm-ai/kaji/packages/daemon/release/selfupdate"
)

func newDaemonCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "daemon", Short: "Manage the local Kaji daemon"}

	var listen, webUIDir string
	var desktopManaged, serviceManaged, webUI, practice bool
	runCmd := &cobra.Command{
		Use:   "run",
		Short: "Run the Kaji daemon in the foreground",
		RunE: func(cmd *cobra.Command, args []string) error {
			if listen == "" {
				listen = os.Getenv("KAJI_LISTEN")
			}
			web, err := resolveWebUI(webUI, webUIDir)
			if err != nil {
				return err
			}
			if !desktopManaged && !practice && selfupdate.Supported {
				return daemoncmd.RunDaemon(listen, serviceManaged, web)
			}
			return daemoncmd.RunDaemonForeground(listen, desktopManaged, serviceManaged, web, practice)
		},
	}
	runCmd.Flags().StringVar(&listen, "listen", "", "Listen address (default 127.0.0.1:6767)")
	runCmd.Flags().BoolVar(&practice, "studio-practice", false, "Run an isolated daily Studio rehearsal with the built-in demo provider only (requires --home and a loopback --listen)")
	runCmd.Flags().BoolVar(&desktopManaged, "desktop-managed", false, "Mark the daemon as launched and managed by the Kaji desktop app")
	_ = runCmd.Flags().MarkHidden("desktop-managed")
	runCmd.Flags().BoolVar(&serviceManaged, "service-managed", false, "Mark the daemon as run by launchd or systemd (`kaji daemon service install`)")
	_ = runCmd.Flags().MarkHidden("service-managed")
	runCmd.Flags().BoolVar(&webUI, "web-ui", false, "Serve the web app at the daemon's HTTP origin: the one built in, as in the Docker image, or that of the release, if it has one ($KAJI_WEB_UI_ENABLED)")
	runCmd.Flags().StringVar(&webUIDir, "web-ui-dir", "", "Serve the web UI from this `nsgo build -target web` directory ($KAJI_WEB_UI_DIR)")

	var removePassword bool
	setPassCmd := &cobra.Command{
		Use:   "set-password [password]",
		Short: "Configure daemon password authentication",
		Long:  "Set the password clients of this computer's daemon have to give. Without an argument it is read from standard input or a prompt that does not echo, so it stays out of the process list and the shell history. An empty password is refused; --remove removes the one that is set.",
		Args: func(cmd *cobra.Command, args []string) error {
			if removePassword && len(args) > 0 {
				return errors.New("supply either a password or --remove")
			}
			return cobra.MaximumNArgs(1)(cmd, args)
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			mgr, err := daemoncmd.OpenLocalConfig("daemon set-password")
			if err != nil {
				return err
			}
			var password string
			if len(args) == 1 {
				password = args[0]
			} else if !removePassword {
				if password, err = toolcmd.ReadSecretValue(os.Stdin, os.Stderr, "the daemon password"); err != nil {
					return err
				}
			}
			// A script whose variable is not set must not take the password away.
			if password == "" && !removePassword {
				return errors.New("no password was given; --remove removes the one that is set")
			}
			// A running daemon may have saved its settings while the prompt waited.
			if _, err := mgr.Reload(); err != nil {
				return err
			}
			if err := mgr.SetPassword(password); err != nil {
				return err
			}
			hash := mgr.Config().PasswordHash
			applied, _, err := daemoncmd.ApplyConfig(mgr.HomeDir())
			if err != nil {
				return err
			}
			if cfg, err := mgr.Reload(); err != nil {
				return err
			} else if cfg.PasswordHash != hash {
				return errors.New("the password was not kept, because the daemon saved its settings at the same moment; run the command again")
			}
			action, done, later := "password_updated", "Daemon password updated.", "Daemon password saved; no running daemon answers, so it applies when the daemon starts."
			if removePassword {
				action, done, later = "password_removed", "Daemon password removed.", "Daemon password removed; no running daemon answers, so it applies when the daemon starts."
			}
			cmdutil.PrintOutput(map[string]any{"action": action, "applied": applied}, func() {
				if applied {
					fmt.Println(done)
				} else {
					fmt.Println(later)
				}
			})
			return nil
		},
	}

	setPassCmd.Flags().BoolVar(&removePassword, "remove", false, "Remove the password instead of setting one")

	cmd.AddCommand(runCmd, daemoncmd.NewDaemonStatusCmd(), daemoncmd.NewDaemonPairCmd(), setPassCmd, daemoncmd.NewDaemonDisconnectCmd())
	cmd.AddCommand(daemoncmd.NewDaemonAccessCmds()...)
	cmd.AddCommand(daemoncmd.NewDaemonLifecycleCmds(bundledCLI)...)
	return cmd
}
