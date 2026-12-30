//go:build !js

package hub

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// probeWhile probes a host pinned to the identity "pinned", whose daemon answers as serverID and calls change before it does.
func probeWhile(t *testing.T, serverID string, change func(m *Manager)) ([]protocol.ConnectedHost, *Manager) {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	m := NewManager(st)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		change(m)
		_, _ = w.Write([]byte(`{"status":"ok","serverId":"` + serverID + `","version":"9.9.9"}`))
	}))
	t.Cleanup(srv.Close)
	if _, err := m.AddHost(protocol.ConnectedHost{ID: "h1", Name: "old", URL: srv.URL, ServerID: "pinned"}); err != nil {
		t.Fatal(err)
	}
	hosts, err := m.ProbeHosts(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return hosts, m
}

func savedHosts(t *testing.T, m *Manager) []protocol.ConnectedHost {
	t.Helper()
	hosts, err := m.ListHosts()
	if err != nil {
		t.Fatal(err)
	}
	return hosts
}

func TestProbeDoesNotBringBackARemovedHost(t *testing.T) {
	probed, m := probeWhile(t, "pinned", func(m *Manager) {
		if err := m.RemoveHost("h1"); err != nil {
			t.Error(err)
		}
	})
	if saved := savedHosts(t, m); len(probed) != 0 || len(saved) != 0 {
		t.Fatalf("removed host is back: probed %+v, saved %+v", probed, saved)
	}
}

func TestProbeKeepsChangesMadeMeanwhile(t *testing.T) {
	name, disabled := "new", true
	probed, m := probeWhile(t, "pinned", func(m *Manager) {
		if _, err := m.UpdateHost(protocol.UpdateConnectedHostRequest{ID: "h1", Name: &name, Disabled: &disabled}); err != nil {
			t.Error(err)
		}
	})
	for _, hosts := range [][]protocol.ConnectedHost{probed, savedHosts(t, m)} {
		if len(hosts) != 1 || hosts[0].Name != "new" || !hosts[0].Disabled || hosts[0].Status != "online" || hosts[0].Version != "9.9.9" {
			t.Fatalf("host after the probe: %+v", hosts)
		}
	}
}

// A host that was paired while the probe waited for it keeps the credential it issued.
func TestProbeKeepsANewCredential(t *testing.T) {
	credential := "issued"
	_, m := probeWhile(t, "pinned", func(m *Manager) {
		if _, err := m.UpdateHost(protocol.UpdateConnectedHostRequest{ID: "h1", AuthToken: &credential}); err != nil {
			t.Error(err)
		}
	})
	if h := savedHosts(t, m)[0]; h.AuthToken != credential {
		t.Fatalf("credential after the probe: %q", h.AuthToken)
	}
}

func TestProbeOfAnotherAddressSaysNothing(t *testing.T) {
	address := "192.0.2.1:6767"
	_, m := probeWhile(t, "pinned", func(m *Manager) {
		if _, err := m.UpdateHost(protocol.UpdateConnectedHostRequest{ID: "h1", URL: &address}); err != nil {
			t.Error(err)
		}
	})
	if h := savedHosts(t, m)[0]; h.URL != "ws://192.0.2.1:6767/ws" || h.Status == "online" {
		t.Fatalf("host after its address changed: %+v", h)
	}
}

func TestProbeKeepsThePinnedIdentity(t *testing.T) {
	for _, answer := range []string{"another", ""} {
		_, m := probeWhile(t, answer, func(*Manager) {})
		if h := savedHosts(t, m)[0]; h.ServerID != "pinned" {
			t.Errorf("a daemon that answers as %q changed the identity to %q", answer, h.ServerID)
		}
	}
}

func TestUpdateHostErrors(t *testing.T) {
	_, m := probeWhile(t, "pinned", func(*Manager) {})
	bad := "nowhere"
	if _, err := m.UpdateHost(protocol.UpdateConnectedHostRequest{ID: "h1", URL: &bad}); err == nil || strings.Contains(err.Error(), "not found") {
		t.Errorf("invalid address: %v", err)
	}
	if _, err := m.UpdateHost(protocol.UpdateConnectedHostRequest{ID: "h2", URL: &bad}); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Errorf("unknown host: %v", err)
	}
}

// probeAnswer probes a host whose saved identity is pinned and whose daemon answers with answer.
func probeAnswer(t *testing.T, pinned string, answer http.HandlerFunc) (protocol.ConnectedHost, *Manager) {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	srv := httptest.NewServer(answer)
	t.Cleanup(srv.Close)
	m := NewManager(st)
	if _, err := m.AddHost(protocol.ConnectedHost{ID: "h1", URL: srv.URL, ServerID: pinned, Version: "1.0.0"}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.ProbeHosts(t.Context()); err != nil {
		t.Fatal(err)
	}
	return savedHosts(t, m)[0], m
}

func TestProbeReportsAnotherIdentity(t *testing.T) {
	answer := "another"
	h, m := probeAnswer(t, "pinned", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"status":"ok","serverId":"` + answer + `","version":"9.9.9"}`))
	})
	if h.Status != LinkError || !strings.Contains(h.Error, "identity changed") || h.Version != "1.0.0" || h.LastSeenAt != nil || h.ServerID != "pinned" {
		t.Errorf("host after another daemon answered: %+v", h)
	}
	answer = "pinned"
	if _, err := m.ProbeHosts(t.Context()); err != nil {
		t.Fatal(err)
	}
	if h := savedHosts(t, m)[0]; h.Status != LinkOnline || h.Error != "" || h.Version != "9.9.9" || h.LastSeenAt == nil {
		t.Errorf("host after its own daemon answered: %+v", h)
	}
}

// The link learns the identity of a new host when it connects, which is also when the host joins the fleet.
func TestProbeLeavesTheIdentityToTheLink(t *testing.T) {
	h, _ := probeAnswer(t, "", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"status":"ok","serverId":"first","version":"9.9.9"}`))
	})
	if h.ServerID != "" || h.Status != LinkOnline {
		t.Errorf("new host after a probe: %+v", h)
	}
}

func TestProbeReadsAShortAnswer(t *testing.T) {
	const size = 64 << 20
	sent := make(chan int, 1)
	probeAnswer(t, "pinned", func(w http.ResponseWriter, _ *http.Request) {
		n, _ := w.Write([]byte(`{"status":"`))
		chunk := []byte(strings.Repeat("a", 64<<10))
		for n < size {
			c, err := w.Write(chunk)
			n += c
			if err != nil {
				break
			}
		}
		sent <- n
	})
	if n := <-sent; n >= size {
		t.Errorf("read the whole answer of %d bytes", n)
	}
}
