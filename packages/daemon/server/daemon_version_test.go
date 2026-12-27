//go:build !js

package server_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestADaemonOfTheDesktopAppIsReplacedByTheApp(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", DesktopManaged: true})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	cl := connectLifecycleTestClient(t, d.WSURL())
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	st, err := cl.DaemonVersions(ctx)
	if err != nil || !st.Managed || st.Version != server.Version {
		t.Fatalf("status %+v, %v", st, err)
	}
	if err := cl.DaemonVersionAction(ctx, protocol.DaemonUpdate); err == nil || !strings.Contains(err.Error(), "desktop app") {
		t.Fatalf("action: %v", err)
	}
}
