//go:build !js && !windows

package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// pushSink is a webhook that stands for a phone.
type pushSink struct {
	*httptest.Server
	bodies chan map[string]any
}

func newPushSink(t *testing.T) pushSink {
	p := pushSink{bodies: make(chan map[string]any, 16)}
	p.Server = httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		p.bodies <- body
	}))
	t.Cleanup(p.Close)
	return p
}

// register makes the sink take finishes as well, which a device does not by default.
func (p pushSink) register(t *testing.T, ctx context.Context, cl *client.Client) {
	t.Helper()
	prefs := protocol.DefaultNotificationPreferences()
	prefs.Events.SessionFinished, prefs.Events.TerminalFinished = true, true
	if _, err := cl.RegisterPushDevice(ctx, protocol.PushDevice{Token: "hook-1", Platform: "webhook", EndpointURL: p.URL, Preferences: &prefs}); err != nil {
		t.Fatal(err)
	}
}

// next returns the notification ID of the next push, which has to be a dismissal or not one.
func (p pushSink) next(t *testing.T, dismissal bool) string {
	t.Helper()
	select {
	case body := <-p.bodies:
		if (body["type"] == "dismiss") != dismissal {
			t.Fatalf("dismissal wanted: %v, got %+v", dismissal, body)
		}
		data, _ := body["data"].(map[string]any)
		id, _ := data["notificationId"].(string)
		return id
	case <-time.After(20 * time.Second):
		t.Fatalf("no push; dismissal wanted: %v", dismissal)
		return ""
	}
}

func (p pushSink) quiet(t *testing.T) {
	t.Helper()
	select {
	case body := <-p.bodies:
		t.Fatalf("an unexpected push: %+v", body)
	case <-time.After(300 * time.Millisecond):
	}
}

func startWithPush(t *testing.T, ctx context.Context, opts Options) (*Daemon, *client.Client) {
	t.Helper()
	opts.ListenAddr = "127.0.0.1:0"
	d, err := Start(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	// Before it closes, or the terminals go on without it.
	t.Cleanup(d.terminals.CloseAll)
	return d, dialTestClient(t, ctx, client.Options{URL: d.WSURL()}, client.EventHandlers{})
}

// Every update restarts the daemon and keeps the terminals, whose notifications are still on the phones then.
func TestTerminalsThatOutliveTheDaemonTakeTheirNotificationsAlong(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	sink := newPushSink(t)
	opts := Options{HomeDir: t.TempDir(), WorkerBinary: exe}
	d, cl := startWithPush(t, ctx, opts)
	sink.register(t, ctx, cl)
	report := func(id, state string) {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(opts.HomeDir, "terminals", id+".json"))
		if err != nil {
			t.Fatal(err)
		}
		var meta struct{ Token string }
		if err := json.Unmarshal(b, &meta); err != nil {
			t.Fatal(err)
		}
		if err := d.terminals.ReportActivity(id, meta.Token, state); err != nil {
			t.Fatal(err)
		}
	}
	var ids []string
	for range 4 {
		term, err := cl.CreateTerminal(ctx, protocol.CreateTerminalRequest{Cwd: t.TempDir()})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, term.ID)
	}
	closed, answered, seen, finished := ids[0], ids[1], ids[2], ids[3]
	notice := func(id string) string { return protocol.TerminalNotificationID("", id) }
	for _, id := range ids {
		if id == finished {
			report(id, protocol.HookActivityRunning)
			report(id, protocol.HookActivityIdle)
		} else {
			report(id, protocol.HookActivityNeedsInput)
		}
		if got := sink.next(t, false); got != notice(id) {
			t.Fatalf("notification %q, want %q", got, notice(id))
		}
	}

	d.Close()
	d, cl = startWithPush(t, ctx, opts)
	sink.quiet(t)
	// An agent that says again that it is idle does not make its finish seen.
	report(finished, protocol.HookActivityIdle)
	sink.quiet(t)
	for id, settle := range map[string]func() error{
		closed:   func() error { return cl.KillTerminal(ctx, closed) },
		answered: func() error { report(answered, protocol.HookActivityRunning); return nil },
		seen:     func() error { _, err := cl.FocusTerminal(ctx, seen); return err },
		finished: func() error { _, err := cl.FocusTerminal(ctx, finished); return err },
	} {
		if err := settle(); err != nil {
			t.Fatal(err)
		}
		if got := sink.next(t, true); got != notice(id) {
			t.Errorf("dismissed %q, want %q", got, notice(id))
		}
	}

	d.Close()
	d, _ = startWithPush(t, ctx, opts)
	sink.quiet(t)
	if left, err := d.store.PushedNotifications(); err != nil || len(left) != 0 {
		t.Errorf("still remembered: %+v, %v", left, err)
	}
}

// Without a worker a terminal ends with its daemon, which closes and can no longer say so. A conversation that nobody has read yet keeps its notification until somebody does.
func TestTheNextDaemonDismissesWhatEndedWithTheLast(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	sink := newPushSink(t)
	opts := Options{HomeDir: t.TempDir()}
	d, cl := startWithPush(t, ctx, opts)
	sink.register(t, ctx, cl)
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), InitialSession: &protocol.SessionConfig{Provider: "demo"}, InitialPrompt: "Say hello"})
	if err != nil || res.Session == nil {
		t.Fatalf("create workspace: %v", err)
	}
	session := protocol.SessionNotificationID(res.Session.ID)
	if got := sink.next(t, false); got != session {
		t.Fatalf("notification %q, want %q", got, session)
	}
	term, err := cl.CreateTerminal(ctx, protocol.CreateTerminalRequest{Cwd: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	d.handleTerminalHookActivity(term.ID, "", "", "needs-input")
	sink.next(t, false)

	d.Close()
	_, cl = startWithPush(t, ctx, opts)
	if got, want := sink.next(t, true), protocol.TerminalNotificationID("", term.ID); got != want {
		t.Errorf("dismissed %q, want %q", got, want)
	}
	sink.quiet(t)
	if _, err := cl.ClearSessionAttention(ctx, res.Session.ID); err != nil {
		t.Fatal(err)
	}
	if got := sink.next(t, true); got != session {
		t.Errorf("dismissed %q, want %q", got, session)
	}
}
