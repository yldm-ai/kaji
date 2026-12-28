//go:build !js

package server

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type bearerTransport struct {
	token string
}

func (b bearerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	if b.token != "" {
		r.Header.Set("Authorization", "Bearer "+b.token)
	}
	return http.DefaultTransport.RoundTrip(r)
}

func connectSessionMCP(ctx context.Context, endpoint, token string) (*sdkmcp.ClientSession, error) {
	transport := &sdkmcp.StreamableClientTransport{
		Endpoint:   endpoint,
		HTTPClient: &http.Client{Transport: bearerTransport{token: token}},
		MaxRetries: -1,
	}
	return sdkmcp.NewClient(&sdkmcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, transport, nil)
}

func TestSessionMCPEndpointAuthenticatesCallerToken(t *testing.T) {
	d, err := Start(Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := d.cfgMgr.SetPassword("hunter2"); err != nil {
		t.Fatal(err)
	}
	ag, err := d.sessions.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	base := "http://" + d.Addr() + "/mcp/sessions"

	cs, err := connectSessionMCP(ctx, base+"?callerSessionId="+ag.ID, d.sessions.SessionToken(ag.ID))
	if err != nil {
		t.Fatalf("session token rejected: %v", err)
	}
	tools, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, tool := range tools.Tools {
		if tool.Name == "create_session" {
			found = strings.Contains(tool.Description, "subagent")
		}
	}
	if !found {
		t.Fatal("session should receive the caller-scoped create_session tool")
	}
	cs.Close()

	if _, err := connectSessionMCP(ctx, base+"?callerSessionId="+ag.ID, "forged"); err == nil {
		t.Fatal("a forged session token must be rejected")
	}
	if _, err := connectSessionMCP(ctx, base, ""); err == nil {
		t.Fatal("an external client without the daemon password must be rejected")
	}
	ext, err := connectSessionMCP(ctx, base, "hunter2")
	if err != nil {
		t.Fatalf("daemon password rejected: %v", err)
	}
	ext.Close()
}

func TestRuntimeToolsPointAtListenAddress(t *testing.T) {
	cases := map[string]string{
		"127.0.0.1:6767": "127.0.0.1:6767",
		"0.0.0.0:6767":   "127.0.0.1:6767",
		"[::]:6767":      "[::1]:6767",
		":6767":          "127.0.0.1:6767",
	}
	for in, want := range cases {
		if got := loopbackAddr(in); got != want {
			t.Errorf("%s: got %s want %s", in, got, want)
		}
	}
}

// An agent in a worker keeps its MCP session while the daemon restarts, and not every client starts a new one.
func TestSessionMCPGoesOnAfterARestart(t *testing.T) {
	home := t.TempDir()
	d, err := Start(Options{HomeDir: home, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	addr := d.Addr()
	ag, err := d.sessions.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	base := "http://" + addr + "/mcp/sessions"
	transport := &sdkmcp.StreamableClientTransport{Endpoint: base + "?callerSessionId=" + ag.ID, HTTPClient: &http.Client{Transport: bearerTransport{token: d.sessions.SessionToken(ag.ID)}}}
	cs, err := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, transport, nil)
	if err != nil {
		t.Fatal(err)
	}
	outside, err := connectSessionMCP(ctx, base, "")
	if err != nil {
		t.Fatal(err)
	}
	d.Close()
	if d, err = Start(Options{HomeDir: home, ListenAddr: addr}); err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	// Long enough for the client's stream to come back too, which ends the session when it is refused.
	time.Sleep(3 * time.Second)
	for range 2 {
		res, err := cs.CallTool(ctx, &sdkmcp.CallToolParams{Name: "report_progress", Arguments: map[string]any{"activity": "Still here"}})
		if err != nil || res.IsError {
			t.Fatalf("after the restart: %+v, %v", res, err)
		}
	}
	if got, _ := d.sessions.Get(ag.ID); got.Progress == nil || got.Progress.Activity != "Still here" {
		t.Errorf("the report did not arrive: %+v", got.Progress)
	}
	if _, err := outside.ListTools(ctx, nil); err == nil {
		t.Error("the session of an outside client went on")
	}
	if _, err := connectSessionMCP(ctx, base+"?callerSessionId="+ag.ID, "wrong"); err == nil {
		t.Error("a wrong token was accepted")
	}
}
