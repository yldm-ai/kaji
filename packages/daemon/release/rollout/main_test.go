//go:build !js && !ios && !android

package rollout

import (
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/coder/websocket"
	jsonv2 "github.com/go-json-experiment/json"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/daemontest"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// daemonVersionEnv makes the test binary stand in for a daemon of that version.
const daemonVersionEnv = "KAJI_TEST_DAEMON_VERSION"

func TestMain(m *testing.M) {
	daemontest.EndWithTests()
	if version := os.Getenv(daemonVersionEnv); version != "" {
		fmt.Fprintln(os.Stderr, standInDaemon(version, os.Args[1:]))
		os.Exit(1)
	}
	os.Exit(m.Run())
}

// standInDaemon answers what devrelease.ProbeBinary asks a new build, until a signal ends it.
func standInDaemon(version string, args []string) error {
	if len(args) < 2 || args[0] != "daemon" || args[1] != "run" {
		return fmt.Errorf("unexpected arguments %q", args)
	}
	flags := flag.NewFlagSet("run", flag.ContinueOnError)
	home, listen := flags.String("home", "", ""), flags.String("listen", "", "")
	if err := flags.Parse(args[2:]); err != nil {
		return err
	}
	info := protocol.ServerInfoPayload{Status: "server_info", ServerID: "stand-in", Version: version, ProtocolVersion: protocol.ProtocolVersion, MinProtocolVersion: protocol.MinProtocolVersion}
	payload, err := jsonv2.Marshal(info)
	if err != nil {
		return err
	}
	answer, err := jsonv2.Marshal(protocol.Envelope{Type: protocol.EnvelopeStatus, Payload: payload})
	if err != nil {
		return err
	}
	l, err := net.Listen("tcp", *listen)
	if err != nil {
		return err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, `{"status":"ok","serverId":%q}`, info.ServerID)
	})
	mux.HandleFunc("/ws", func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		// Whatever comes after the greeting, such as the request to stop, ends the connection. The caller then sends a signal.
		defer conn.CloseNow()
		if _, _, err := conn.Read(r.Context()); err != nil {
			return
		}
		if err := conn.Write(r.Context(), websocket.MessageText, answer); err != nil {
			return
		}
		_, _, _ = conn.Read(r.Context())
	})
	mgr, err := config.Open(*home)
	if err != nil {
		return err
	}
	if err := mgr.WritePID(config.PIDRecord{PID: os.Getpid(), ListenAddr: l.Addr().String(), ServerID: info.ServerID, Version: version, StartedAt: time.Now()}); err != nil {
		return err
	}
	return http.Serve(l, mux)
}
