//go:build !js && !windows

package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestAClosedTerminalTakesItsNotificationAlong closes a terminal whose agent waits for an answer: the phones that showed that are told to take it away, and nothing about the terminal is kept.
func TestAClosedTerminalTakesItsNotificationAlong(t *testing.T) {
	bodies := make(chan map[string]any, 16)
	hook := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		bodies <- body
	}))
	defer hook.Close()
	d := startTestDaemon(t, t.TempDir())
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	cl := dialTestClient(t, ctx, client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if _, err := cl.RegisterPushDevice(ctx, protocol.PushDevice{Token: "hook-1", Platform: "webhook", EndpointURL: hook.URL}); err != nil {
		t.Fatal(err)
	}
	term, err := cl.CreateTerminal(ctx, protocol.CreateTerminalRequest{Cwd: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	next := func(what string) map[string]any {
		t.Helper()
		select {
		case body := <-bodies:
			return body
		case <-time.After(10 * time.Second):
			t.Fatalf("no %s", what)
			return nil
		}
	}
	d.handleTerminalHookActivity(term.ID, "", "", "needs-input")
	if push := next("notification"); push["type"] == "dismiss" {
		t.Fatalf("notification: %+v", push)
	}
	if err := cl.KillTerminal(ctx, term.ID); err != nil {
		t.Fatal(err)
	}
	if push := next("dismissal"); push["type"] != "dismiss" {
		t.Errorf("after the terminal closed: %+v", push)
	}
	// Hooks may still report about it, or about a terminal that this daemon never had.
	d.handleTerminalHookActivity(term.ID, "", "", "running")
	d.handleTerminalHookActivity("term-of-nobody", "", "", "running")
	d.attn.mu.Lock()
	defer d.attn.mu.Unlock()
	if len(d.attn.terminals) != 0 {
		t.Errorf("still kept: %+v", d.attn.terminals)
	}
}
