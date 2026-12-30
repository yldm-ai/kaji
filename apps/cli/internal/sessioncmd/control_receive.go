//go:build !js

package sessioncmd

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/daemon/automation/eventhooks"
	"github.com/yldm-ai/kaji/packages/daemon/system/service"
)

const defaultReceiveListen = "127.0.0.1:9000"

type receiveFlags struct{ listen, file, secretFile string }

func newControlReceiveCmd() *cobra.Command {
	var f receiveFlags
	cmd := &cobra.Command{
		Use:   "receive",
		Short: "Receive the events of a control center and append each once to a file",
		Long:  "Receive the events that a control center or a daemon posts to its webhook, and append each to a file as a line {\"ts\": <arrival in Unix seconds>, \"body\": \"<the event as JSON>\"}. An event is acknowledged once it is on disk, so the sender keeps it while the receiver or its computer is down; what gets over 30 minutes old arrives as one events.backlog. Of those, only a question that is still open arrives itself, for a day. Read the file with kaji control follow, which prints each event once. After a restart the receiver goes on with the file, and leaves out what it has by the ID and by the number of the host. With install it runs as a systemd user service from the boot on.",
		Example: "  kaji control receive --file events.jsonl\n" +
			"  kaji control receive install --file ~/events.jsonl --listen 127.0.0.1:9000\n" +
			"  kaji daemon config set control_center.webhook_url http://127.0.0.1:9000/",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			return f.serve(ctx, slog.New(slog.NewTextHandler(os.Stderr, nil)))
		},
	}
	flags := cmd.PersistentFlags()
	flags.StringVar(&f.listen, "listen", defaultReceiveListen, "Address to receive events on; one that other computers reach needs --secret-file")
	flags.StringVar(&f.file, "file", "", "File to append the events to")
	flags.StringVar(&f.secretFile, "secret-file", "", "File with control_center.secret; events that are not signed with it are refused")

	install := &cobra.Command{
		Use:   "install",
		Short: "Run the receiver as a systemd user service that starts with the computer",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if _, err := f.check(); err != nil {
				return err
			}
			exe, err := os.Executable()
			if err != nil {
				return err
			}
			path, err := service.InstallReceiver(append([]string{exe}, f.args()...))
			if err != nil {
				return err
			}
			if err := awaitReceiver(cmd.Context(), f.listen); err != nil {
				return err
			}
			cmdutil.PrintOutput(map[string]string{"path": path, "listen": f.listen, "file": f.file}, func() {
				fmt.Printf("The receiver runs on %s and writes to %s: %s\n", f.listen, f.file, path)
			})
			if !service.Lingers() {
				fmt.Fprintln(os.Stderr, "To keep it running after logout and start it at boot, run: loginctl enable-linger $USER")
			}
			return nil
		},
	}
	uninstall := &cobra.Command{
		Use:   "uninstall",
		Short: "Stop the service of the receiver and remove it; the file with the events stays",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			if err := service.UninstallReceiver(); err != nil {
				return err
			}
			cmdutil.PrintOutput(map[string]bool{"removed": true}, func() { fmt.Println("Removed the service of the receiver.") })
			return nil
		},
	}
	cmd.AddCommand(install, uninstall)
	return cmd
}

// check completes the paths and returns the secret, "" without one.
func (f *receiveFlags) check() (secret string, err error) {
	if f.file == "" {
		return "", errors.New("--file names the file to append the events to")
	}
	if f.file, err = filepath.Abs(f.file); err != nil {
		return "", err
	}
	if f.secretFile != "" {
		if f.secretFile, err = filepath.Abs(f.secretFile); err != nil {
			return "", err
		}
		b, err := os.ReadFile(f.secretFile)
		if err != nil {
			return "", err
		}
		if secret = strings.TrimSpace(string(b)); secret == "" {
			return "", fmt.Errorf("%s has no secret", f.secretFile)
		}
	}
	host, _, err := net.SplitHostPort(f.listen)
	if err != nil {
		return "", fmt.Errorf("--listen: %w", err)
	}
	if addr, err := netip.ParseAddr(host); secret == "" && host != "localhost" && (err != nil || !addr.IsLoopback()) {
		return "", fmt.Errorf("%s can be reached by other computers, so --secret-file is needed", f.listen)
	}
	return secret, nil
}

func (f *receiveFlags) args() []string {
	args := []string{"control", "receive", "--listen", f.listen, "--file", f.file}
	if f.secretFile != "" {
		args = append(args, "--secret-file", f.secretFile)
	}
	return args
}

// serve receives events until ctx ends.
func (f *receiveFlags) serve(ctx context.Context, log *slog.Logger) error {
	secret, err := f.check()
	if err != nil {
		return err
	}
	r, err := eventhooks.OpenReceiver(f.file, secret, log)
	if err != nil {
		return err
	}
	defer r.Close()
	ln, err := net.Listen("tcp", f.listen)
	if err != nil {
		return err
	}
	log.Info("receiving events", "listen", ln.Addr().String(), "file", f.file, "signed", secret != "")
	srv := &http.Server{Handler: r, ReadHeaderTimeout: 10 * time.Second, ReadTimeout: time.Minute}
	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()
	select {
	case err := <-served:
		return err
	case <-ctx.Done():
	}
	// The event that is being written is still answered. Shutdown takes up to 6 seconds to give up on a connection that sent no request.
	end, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	return srv.Shutdown(end)
}

// awaitReceiver waits until the installed receiver answers, which it does not while another program has its port.
func awaitReceiver(ctx context.Context, listen string) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	host, port, _ := net.SplitHostPort(listen)
	if addr, err := netip.ParseAddr(host); host == "" || err == nil && addr.IsUnspecified() {
		host = "127.0.0.1"
	}
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+net.JoinHostPort(host, port)+"/", nil)
		if err != nil {
			return err
		}
		if resp, err := http.DefaultClient.Do(req); err == nil {
			_ = resp.Body.Close()
			if resp.Header.Get(eventhooks.ReceiverHeader) != "" {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("the service is installed, but the receiver does not answer on %s; another program may have the port: journalctl --user -u %s", listen, service.ReceiverUnitName)
		case <-time.After(200 * time.Millisecond):
		}
	}
}
