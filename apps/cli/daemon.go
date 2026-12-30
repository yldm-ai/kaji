//go:build !js

package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/apps/cli/internal/daemoncmd"
	"github.com/yldm-ai/kaji/apps/cli/internal/toolcmd"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/release/selfupdate"
	"github.com/yldm-ai/kaji/packages/protocol"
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

	var anyTLSLink, pairPreset string
	pairCmd := &cobra.Command{
		Use:   "pair",
		Short: "Print a pairing link for mobile or remote clients",
		RunE: func(cmd *cobra.Command, args []string) error {
			if anyTLSLink == "-" {
				line, err := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
				if err != nil && (err != io.EOF || line == "") {
					return err
				}
				anyTLSLink = strings.TrimSpace(line)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			preset := protocol.AccessPreset(strings.TrimSpace(pairPreset))
			if preset == "" {
				preset = protocol.PresetOwner
				if access := cl.ServerInfo().Access; access != nil && protocol.PresetFor(access.Permissions) != protocol.PresetOwner {
					preset = protocol.PresetOperator
				}
			}
			inv, err := cl.CreateInvitation(ctx, protocol.CreateInvitationRequest{Preset: preset})
			if err != nil {
				return err
			}
			offer, link := inv.Offer, inv.Link
			if anyTLSLink != "" {
				if offer, link, err = daemoncmd.OfferThroughAnyTLS(offer, anyTLSLink); err != nil {
					return err
				}
			}
			cmdutil.PrintOutput(map[string]any{"offer": offer, "url": link, "preset": preset}, func() {
				if qr, err := cmdutil.TerminalQR(link); err == nil {
					fmt.Print(qr)
				}
				switch preset {
				case protocol.PresetOwner:
					fmt.Println("Whoever opens this link gets owner access: full control of this computer and the computers connected to it, with their screens and settings. --preset operator or --preset viewer gives less.")
				case protocol.PresetOperator:
					fmt.Println("Whoever opens this link gets operator access: sessions, files, terminals and workspaces, but no screens or settings.")
				case protocol.PresetViewer:
					fmt.Println("Whoever opens this link gets viewer access: it reads workspaces and sessions and changes nothing.")
				}
				fmt.Println("Pairing link:")
				fmt.Println(link)
			})
			return nil
		},
	}

	pairCmd.Flags().StringVar(&anyTLSLink, "anytls", "", "Lead the paired device through an AnyTLS server: anytls://password@server:port/?daemon=<this computer's LAN address>, or - to read the link from standard input. The pairing link then holds the AnyTLS password")
	pairCmd.Flags().StringVar(&pairPreset, "preset", "", "Access preset for the paired device: owner, operator, or viewer (default owner)")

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

	cmd.AddCommand(runCmd, daemoncmd.NewDaemonStatusCmd(), pairCmd, setPassCmd, daemoncmd.NewDaemonDisconnectCmd())
	cmd.AddCommand(daemoncmd.NewDaemonAccessCmds()...)
	cmd.AddCommand(daemoncmd.NewDaemonLifecycleCmds(bundledCLI)...)
	return cmd
}
