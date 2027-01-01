//go:build !js

package daemoncmd

import (
	"cmp"
	"context"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// canaryAgent is the demo agent under the name of a real one, with full access as its default like those.
type canaryAgent struct {
	*providers.MockProvider
	id string
}

func (a canaryAgent) ID() string { return a.id }

func (a canaryAgent) Snapshot(ctx context.Context) protocol.ProviderSnapshotEntry {
	snap := a.MockProvider.Snapshot(ctx)
	snap.Provider, snap.DefaultModeID = a.id, protocol.SessionModeFullAccess
	return snap
}

// canaryHosts starts a control computer and a host with these agents, and returns the fleet of the first, a client of the second and the ID of the second at the first.
func canaryHosts(t *testing.T, agents ...providers.Provider) (canaryFleet, *client.Client, string) {
	t.Helper()
	start := func(agents ...providers.Provider) (*server.Daemon, func(context.Context) (*client.Client, error)) {
		d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", Providers: agents})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(d.Close)
		return d, func(ctx context.Context) (*client.Client, error) {
			cl := client.New(client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
			return cl, cl.Connect(ctx)
		}
	}
	connect := func(dial func(context.Context) (*client.Client, error)) *client.Client {
		cl, err := dial(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = cl.Close() })
		return cl
	}
	_, dial := start()
	node, dialNode := start(agents...)
	cl := connect(dial)
	h, err := cl.AddHubHost(t.Context(), protocol.ConnectedHost{Name: "node", URL: node.WSURL()})
	if err != nil {
		t.Fatal(err)
	}
	// On a busy computer the first try to reach it can fail.
	for end := time.Now().Add(30 * time.Second); h.Status != "online" && time.Now().Before(end); {
		h.Status = ""
		h = settledHost(t.Context(), cl, h)
	}
	if h.Status != "online" {
		t.Fatalf("the host is %s: %s", h.Status, h.Error)
	}
	return canaryFleet{dial: dial}, connect(dialNode), h.ID
}

func TestTheModesThatACanaryIsStartedIn(t *testing.T) {
	t.Setenv("KAJI_HOST", "")
	f, node, host := canaryHosts(t, canaryAgent{providers.NewMockProvider(), "agent"})
	for _, as := range []protocol.ClientType{protocol.ClientDesktop, protocol.ClientCLI} {
		for _, mode := range []string{protocol.SessionModeDefault, ""} {
			if got, err := f.StartMode(t.Context(), host, as, "agent", mode); err != nil || got != cmp.Or(mode, protocol.SessionModeFullAccess) {
				t.Errorf("%s with the mode %q: %q, %v", as, mode, got, err)
			}
		}
	}
	if left, err := node.ListSessions(t.Context(), "", true); err != nil || len(left) != 0 {
		t.Errorf("%d sessions are left, %v", len(left), err)
	}
	if got, err := f.StartMode(t.Context(), host, protocol.ClientCLI, "nobody", ""); err == nil {
		t.Errorf("an agent that is not there started in %q", got)
	}
}
