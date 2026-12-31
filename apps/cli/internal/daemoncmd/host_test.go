//go:build !js

package daemoncmd

import (
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Hosts are named by their label everywhere else, so removing and changing one takes it too.
func TestASavedHostIsFoundByItsLabel(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cl.Close() })
	saved, err := cl.AddHubHost(t.Context(), protocol.ConnectedHost{Name: "Büro 東京", URL: "ws://127.0.0.1:1/ws"})
	if err != nil {
		t.Fatal(err)
	}
	for _, ref := range []string{saved.ID, "Büro 東京", "büro 東京"} {
		if h, err := findSavedHost(t.Context(), cl, ref); err != nil || h.ID != saved.ID {
			t.Errorf("%q is %q (%v)", ref, h.ID, err)
		}
	}
	if h, err := findSavedHost(t.Context(), cl, "lake"); err == nil || !strings.Contains(err.Error(), "kaji host ls") {
		t.Errorf("an unknown label is %q (%v)", h.ID, err)
	}
}

// Adding a host said only that it was saved, also when nothing answers at the address.
func TestAnAddedHostSaysWhetherItAnswers(t *testing.T) {
	start := func() *server.Daemon {
		d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(d.Close)
		return d
	}
	here, there, gone := start(), start(), start()
	closed := gone.WSURL()
	gone.Close()
	cl := client.New(client.Options{URL: here.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cl.Close() })
	add := func(name, url string) protocol.ConnectedHost {
		h, err := cl.AddHubHost(t.Context(), protocol.ConnectedHost{Name: name, URL: url})
		if err != nil {
			t.Fatal(err)
		}
		return settledHost(t.Context(), cl, h)
	}
	if h := add("there", there.WSURL()); h.Status != "online" || h.Error != "" {
		t.Errorf("a host that answers is %q (%s)", h.Status, h.Error)
	}
	if h := add("gone", closed); h.Status != "offline" || !strings.Contains(h.Error, "connection refused") {
		t.Errorf("a host that does not answer is %q (%s)", h.Status, h.Error)
	}
}
