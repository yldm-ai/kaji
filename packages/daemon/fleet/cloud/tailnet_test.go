//go:build !js

package cloud

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
	"tailscale.com/client/tailscale/v2"
)

const testTailnetAddress = "100.101.102.103"

// fakeTailnet has the devices by name. via lists the address that each script went to.
type fakeTailnet struct {
	mu        sync.Mutex
	devices   map[string]bool
	keys      int
	via       []string
	removeErr error
	closed    bool // the access rules let nobody reach the nodes
}

func (f *fakeTailnet) Key(context.Context, protocol.CloudTailscale, string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.keys++
	return "tskey-auth-secret", nil
}

func (f *fakeTailnet) Remove(_ context.Context, _ protocol.CloudTailscale, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.removeErr != nil {
		return f.removeErr
	}
	delete(f.devices, name)
	return nil
}

func (f *fakeTailnet) set(fn func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn()
}

// join puts m into a tailnet.
func (f *fakeTailnet) join(w *world, m *Manager) {
	f.devices = map[string]bool{}
	w.set(func() {
		w.pool.Tailscale = protocol.CloudTailscale{ClientID: "k123", SecretFile: "/secret"}
	})
	run := m.o.Run
	m.o.Tailnet = f
	m.o.Run = func(ctx context.Context, target sshtunnel.Target, script string) (string, error) {
		_, address, _ := strings.Cut(target.Host, "@")
		f.mu.Lock()
		f.via = append(f.via, address)
		joins := strings.Contains(script, "tailscale up")
		if joins {
			for id := range w.machines {
				f.devices[tokenName(id)] = true
			}
		}
		closed := f.closed && address == testTailnetAddress
		f.mu.Unlock()
		if closed {
			return "", errors.New("connection timed out")
		}
		if joins {
			return testTailnetAddress + "\n", nil
		}
		return run(ctx, target, script)
	}
}

func TestNodeWorksInTheTailnetAndLeavesIt(t *testing.T) {
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		f := &fakeTailnet{}
		f.join(w, m)
		n := order(t, m, protocol.CloudNodeSpec{}, "echo tools")
		pass(time.Second)
		ready := onlyNode(t, m, protocol.CloudNodeReady)
		if ready.Address != testAddress || ready.TailnetAddress != testTailnetAddress || !f.devices[tokenName(n.ID)] {
			t.Fatalf("node = %+v, devices = %v", ready, f.devices)
		}
		if uri := w.hosts[n.HostID]; !strings.HasPrefix(uri, "ssh://kaji@"+testTailnetAddress) {
			t.Fatalf("builds go to %q", uri)
		}
		// Ready, disk and join go to the public address, and nothing after them.
		if i := slices.Index(f.via, testTailnetAddress); i != 3 || slices.Contains(f.via[i:], testAddress) {
			t.Fatalf("scripts went to %v", f.via)
		}
		if strings.Contains(w.userData, "tskey") {
			t.Error("the key is in the user data")
		}
		hosts, err := os.ReadFile(filepath.Join(m.dir(n.ID), knownHostsFile))
		if err != nil || !strings.HasPrefix(string(hosts), testAddress+","+testTailnetAddress+" ") {
			t.Fatalf("known hosts = %s, %v", hosts, err)
		}

		// A device that stays is no reason to keep paying, but the node is not forgotten before it is gone.
		f.set(func() { f.removeErr = errors.New("api down") })
		pass(40 * time.Minute)
		if left := onlyNode(t, m, protocol.CloudNodeDestroying); len(w.machines) != 0 || !strings.Contains(left.Error, "api down") {
			t.Fatalf("node = %+v, machines = %v", left, w.machines)
		}
		f.set(func() { f.removeErr = nil })
		pass(10 * time.Minute)
		if len(nodesOf(t, m)) != 0 || len(f.devices) != 0 {
			t.Fatalf("left over: %+v %v", nodesOf(t, m), f.devices)
		}
	})
}

func TestNodeDoesNotFallBackToItsPublicAddress(t *testing.T) {
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		f := &fakeTailnet{closed: true}
		f.join(w, m)
		order(t, m, protocol.CloudNodeSpec{}, "")
		pass(10 * time.Minute)
		n := onlyNode(t, m, protocol.CloudNodeFailed)
		if !strings.Contains(n.Error, "access rules") || len(w.hosts) != 0 || len(w.machines) != 0 || len(f.devices) != 0 {
			t.Fatalf("node = %+v, hosts = %v, machines = %v, devices = %v", n, w.hosts, w.machines, f.devices)
		}
	})
}

func TestNoMachineIsMadeThatTheTailnetCannotTake(t *testing.T) {
	for name, c := range map[string]struct {
		prepare func(*fakeTailnet, *Manager)
		want    string
	}{
		"this computer is not in it":  {func(_ *fakeTailnet, m *Manager) { m.o.OnTailnet = func() bool { return false } }, "does not run on this computer"},
		"the OAuth client is refused": {func(f *fakeTailnet, _ *Manager) { f.removeErr = errors.New("unauthorized") }, "unauthorized"},
	} {
		t.Run(name, func(t *testing.T) {
			bubble(t, func(t *testing.T, w *world, m *Manager) {
				f := &fakeTailnet{}
				f.join(w, m)
				c.prepare(f, m)
				order(t, m, protocol.CloudNodeSpec{}, "")
				pass(5 * time.Minute)
				if n := onlyNode(t, m, protocol.CloudNodeFailed); w.creates != 0 || !strings.Contains(n.Error, c.want) {
					t.Fatalf("node = %+v, creates = %d", n, w.creates)
				}
			})
		})
	}
}

// TestStoppedNodeJoinsAgain: Tailscale forgets an ephemeral device that is offline.
func TestStoppedNodeJoinsAgain(t *testing.T) {
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		f := &fakeTailnet{}
		f.join(w, m)
		n := order(t, m, protocol.CloudNodeSpec{}, "")
		pass(time.Second)
		m.Close()
		w.set(func() {
			rec := w.records[n.ID]
			rec.Node.Phase = protocol.CloudNodeBooting
			w.records[n.ID] = rec
		})
		again := w.manager(t, m.o.Dir)
		defer again.Close()
		again.o.Run, again.o.Tailnet = m.o.Run, f
		f.set(func() { f.via = nil })
		pass(time.Minute)
		if onlyNode(t, again, protocol.CloudNodeReady); f.keys != 2 || f.via[0] != testAddress {
			t.Fatalf("keys = %d, scripts went to %v", f.keys, f.via)
		}
	})
}

// TestTailscaleAPI runs the client against an API that records what it is asked.
func TestTailscaleAPI(t *testing.T) {
	var deleted []string
	var created tailscale.CreateKeyRequest
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v2/oauth/token", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if _, secret, _ := r.BasicAuth(); secret != "s3cret" && r.FormValue("client_secret") != "s3cret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"access_token":"t","token_type":"Bearer","expires_in":3600}`))
	})
	mux.HandleFunc("POST /api/v2/tailnet/-/keys", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&created)
		_, _ = w.Write([]byte(`{"id":"k1","key":"tskey-auth-x"}`))
	})
	mux.HandleFunc("GET /api/v2/tailnet/-/devices", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"devices": []tailscale.Device{
			{NodeID: "mine", Hostname: "kaji-node-a", IsEphemeral: true, Tags: []string{"tag:kaji-node"}},
			{NodeID: "other-node", Hostname: "kaji-node-b", IsEphemeral: true, Tags: []string{"tag:kaji-node"}},
			{NodeID: "a-laptop", Hostname: "kaji-node-a"},
		}})
	})
	mux.HandleFunc("DELETE /api/v2/device/{id}", func(_ http.ResponseWriter, r *http.Request) { deleted = append(deleted, r.PathValue("id")) })
	srv := httptest.NewServer(mux)
	defer srv.Close()
	base, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(secret, []byte("s3cret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	api, c := Tailscale{base: base}, protocol.CloudTailscale{ClientID: "k", SecretFile: secret, Tag: "tag:kaji-node"}
	key, err := api.Key(t.Context(), c, "kaji-node-a")
	device := created.Capabilities.Devices.Create
	if err != nil || key != "tskey-auth-x" || !device.Ephemeral || !device.Preauthorized || device.Reusable || !slices.Equal(device.Tags, []string{"tag:kaji-node"}) || created.ExpirySeconds != 600 {
		t.Fatalf("key = %q, %v, request = %+v", key, err, created)
	}
	if err := api.Remove(t.Context(), c, "kaji-node-a"); err != nil || !slices.Equal(deleted, []string{"mine"}) {
		t.Fatalf("removed %v, %v", deleted, err)
	}
}
