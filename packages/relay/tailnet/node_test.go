//go:build !js

package tailnet_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay/tailnet"
	"tailscale.com/ipn"
	"tailscale.com/tstest/integration"
	"tailscale.com/tstest/integration/testcontrol"
	"tailscale.com/types/logger"
)

func TestTwoNodes(t *testing.T) {
	for _, k := range []string{"TS_AUTHKEY", "TS_AUTH_KEY", "TS_CLIENT_SECRET", "TS_CLIENT_ID", "TS_ID_TOKEN", "TSNET_FORCE_LOGIN"} {
		t.Setenv(k, "")
	}
	control := &testcontrol.Server{RequireAuth: true, DERPMap: integration.RunDERPAndSTUN(t, logger.Discard, "127.0.0.1")}
	control.HTTPTestServer = httptest.NewUnstartedServer(control)
	control.HTTPTestServer.Start()
	defer control.HTTPTestServer.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	wait := func(node *tailnet.Node) string {
		t.Helper()
		for {
			st, err := node.Manage(ctx, protocol.TailnetRequest{Action: "status"})
			if err != nil {
				t.Fatal(err)
			}
			if st.IP != "" {
				return st.IP
			}
			if st.AuthURL != "" {
				control.CompleteAuth(st.AuthURL)
			}
			select {
			case <-ctx.Done():
				t.Fatalf("timed out in %s", st.State)
			case <-time.After(100 * time.Millisecond):
			}
		}
	}
	login := func(node *tailnet.Node) string {
		t.Helper()
		if _, err := node.Manage(ctx, protocol.TailnetRequest{Action: "login", ControlURL: control.HTTPTestServer.URL}); err != nil {
			t.Fatal(err)
		}
		return wait(node)
	}
	host := tailnet.New(t.TempDir(), "kaji-host", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "host") }))
	defer host.Close()
	ip := login(host)
	home := t.TempDir()
	phone := tailnet.New(home, "kaji-phone", nil)
	defer phone.Close()
	phoneIP := login(phone)
	if phoneIP == ip {
		t.Fatal("host and phone must have distinct identities")
	}
	check := func(node *tailnet.Node) {
		t.Helper()
		tr := &http.Transport{DialContext: node.Dial}
		defer tr.CloseIdleConnections()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+ip+":6767/", nil)
		if err != nil {
			t.Fatal(err)
		}
		res, err := tr.RoundTrip(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, err := io.ReadAll(res.Body)
		if err != nil || string(b) != "host" {
			t.Fatalf("wrong response: %q %v", b, err)
		}
	}
	check(phone)
	if c, err := phone.Dial(ctx, "tcp", "100.100.100.100:6767"); err == nil {
		_ = c.Close()
		t.Fatal("dialed an address outside the peer map")
	}
	phone.Close()
	resume := func() *tailnet.Node {
		t.Helper()
		node := tailnet.New(home, "kaji-phone", nil)
		t.Cleanup(node.Close)
		if err := node.Resume(); err != nil {
			t.Fatal(err)
		}
		if wait(node) != phoneIP {
			t.Fatal("lost identity on restart")
		}
		check(node)
		return node
	}
	resume().Close()
	// Tailscale before v1.106.8 stored no additional machine keys. A node with such a state stays signed in and gets them.
	state := filepath.Join(home, "identity", "tailscaled.state")
	stored := readState(t, state)
	if len(stored[ipn.MachineKeySetStateKey]) == 0 {
		t.Fatal("no additional machine keys in the state")
	}
	delete(stored, ipn.MachineKeySetStateKey)
	data, err := json.Marshal(stored)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(state, data, 0600); err != nil {
		t.Fatal(err)
	}
	next := resume()
	if len(readState(t, state)[ipn.MachineKeySetStateKey]) == 0 {
		t.Fatal("an older state got no additional machine keys")
	}
	st, err := next.Manage(ctx, protocol.TailnetRequest{Action: "logout"})
	if err != nil || st.State != "Off" {
		t.Fatalf("logout: %s %v", st.State, err)
	}
	if conn, err := next.Dial(ctx, "tcp", ip+":6767"); err == nil {
		conn.Close()
		t.Fatal("dial after logout")
	}
}

func readState(t *testing.T, path string) map[ipn.StateKey][]byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var stored map[ipn.StateKey][]byte
	if err := json.Unmarshal(data, &stored); err != nil {
		t.Fatal(err)
	}
	return stored
}

func TestEndpointRestrictions(t *testing.T) {
	for _, raw := range []string{"ws://100.85.44.13:6767/relay/ws", "ws://[fd7a:115c:a1e0::1]:6767/relay/ws"} {
		if !tailnet.ValidEndpoint(raw) {
			t.Errorf("valid endpoint rejected: %s", raw)
		}
	}
	for _, raw := range []string{"ws://localhost:6767/relay/ws", "ws://192.168.0.4:6767/relay/ws", "ws://100.85.44.13:22/relay/ws", "ws://100.85.44.13:6767/ws", "ws://100.85.44.13:6767/relay/ws?foo", "ws://u@100.85.44.13:6767/relay/ws", "ws://example.com:6767/relay/ws"} {
		if tailnet.ValidEndpoint(raw) {
			t.Errorf("unsafe endpoint accepted: %s", raw)
		}
	}
}

func TestControlURLAndEnvironment(t *testing.T) {
	node := tailnet.New(t.TempDir(), "test", nil)
	defer node.Close()
	for _, u := range []string{"http://headscale.example.com", "https://user:password@example.com", "not a URL", "file:///etc/hosts"} {
		if _, err := node.Manage(t.Context(), protocol.TailnetRequest{Action: "login", ControlURL: u}); err == nil {
			t.Fatal("accepted invalid control address")
		}
	}
	t.Setenv("TS_AUTH_KEY", "conflicting")
	if _, err := node.Manage(t.Context(), protocol.TailnetRequest{Action: "login", ControlURL: "https://control.example.com"}); err == nil {
		t.Fatal("attempted login with ambient credentials")
	}
	st, err := node.Manage(t.Context(), protocol.TailnetRequest{Action: "status"})
	if err != nil || st.State != "Off" || st.ControlURL != "" {
		t.Fatal("invalid login changed preferences")
	}
}
