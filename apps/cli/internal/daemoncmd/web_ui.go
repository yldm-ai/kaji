//go:build !js

package daemoncmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	jsonv2 "github.com/go-json-experiment/json"
	jsonv1 "github.com/go-json-experiment/json/v1"
	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// webUIWait is how long `kaji daemon web-ui on` waits for the download before it leaves the rest to the daemon.
const webUIWait = 3 * time.Minute

// newDaemonWebUICmd turns the web app at the daemon's address on or off and shows its state.
func newDaemonWebUICmd() *cobra.Command {
	return &cobra.Command{
		Use:   "web-ui [on|off]",
		Short: "Show, start or stop the Kaji app for the browser at the daemon's address",
		Long: "Show, start or stop the Kaji app for the browser at the daemon's address. Official releases have no web app: start the daemon with --web-ui-dir and the folder of a web build, or use the Docker image, which has one built in. Once it is on, the daemon also takes one from its own release, if that has one. Neither its address nor who may connect changes: by default only this computer can open it.\n\n" +
			"To open it from another computer, forward the port, for example with ssh -L 6767:127.0.0.1:6767 <this computer>.",
		Args:      cobra.MaximumNArgs(1),
		ValidArgs: []string{"on", "off"},
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				return showWebUI(cmd.Context())
			}
			on := args[0] == "on"
			if !on && args[0] != "off" {
				return fmt.Errorf("unknown choice %q (want on or off)", args[0])
			}
			mgr, err := OpenLocalConfig("daemon web-ui " + args[0])
			if err != nil {
				return err
			}
			if _, err := mgr.SetConfigValue("web_ui.enabled", on); err != nil {
				return err
			}
			applied, _, err := ApplyConfig(mgr.HomeDir())
			if err != nil {
				return err
			}
			if !applied {
				cmdutil.PrintOutput(map[string]any{"action": "saved", "applied": false}, func() { fmt.Println("Saved; it applies when the daemon starts.") })
				return nil
			}
			return waitWebUI(cmd.Context(), on)
		},
	}
}

// showWebUI prints the state of the web app of any daemon.
func showWebUI(ctx context.Context) error {
	st, addr, err := readWebUI(ctx)
	if err != nil {
		return err
	}
	printWebUI(st, addr)
	return nil
}

// waitWebUI prints the state once the download has ended, one way or the other.
func waitWebUI(ctx context.Context, on bool) error {
	for deadline, told := time.Now().Add(webUIWait), false; ; {
		st, addr, err := readWebUI(ctx)
		if err != nil {
			return err
		}
		if !on && st.State != "" {
			return errors.New("saved, but this daemon was started with --web-ui or a web build of its own, so it goes on")
		}
		if st.State != protocol.WebUIFetching || time.Now().After(deadline) {
			printWebUI(st, addr)
			return nil
		}
		if !told {
			fmt.Fprintln(os.Stderr, "Looking for the web app of this release...")
			told = true
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

func readWebUI(ctx context.Context) (st protocol.WebUIStatus, addr string, err error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
	if err != nil {
		return st, "", fmt.Errorf("daemon unreachable (%w)", err)
	}
	defer cl.Close()
	status, err := cl.DaemonStatus(ctx)
	if err != nil {
		return st, "", err
	}
	if _, ok := status["webUi"]; !ok {
		return st, "", errors.New("this daemon is older than the web app: update it first")
	}
	return webUIStatus(status), fmt.Sprint(status["listenAddr"]), nil
}

// webUIStatus reads the web app out of a daemon status. It is empty for a daemon that predates it.
func webUIStatus(status map[string]any) (st protocol.WebUIStatus) {
	if data, err := jsonv2.Marshal(status["webUi"], jsonv1.DefaultOptionsV1()); err == nil {
		_ = jsonv2.Unmarshal(data, &st, jsonv1.DefaultOptionsV1())
	}
	return st
}

func printWebUI(st protocol.WebUIStatus, addr string) {
	out := map[string]any{"state": st.State, "version": st.Version, "error": st.Error}
	if st.State == protocol.WebUIReady {
		out["url"] = "http://" + addr + "/"
	}
	cmdutil.PrintOutput(out, func() { fmt.Println(webUILine(st, addr)) })
}

func webUILine(st protocol.WebUIStatus, addr string) string {
	switch st.State {
	case protocol.WebUIReady:
		line := fmt.Sprintf("http://%s/ (app %s)", addr, st.Version)
		if st.Error != "" {
			line += "; a newer one is not here: " + st.Error
		}
		return line
	case protocol.WebUIFetching:
		return "looking for the web app of this release"
	case protocol.WebUIMissing:
		return "on, but " + st.Error + ". `kaji daemon run --web-ui-dir <folder>` serves a web build, and the Docker image has one built in"
	case protocol.WebUIFailed:
		return "on, but the web app is not here: " + st.Error + ". The daemon keeps looking for it"
	}
	return "off"
}
