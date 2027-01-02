//go:build !js

package daemoncmd

import (
	"cmp"
	"context"
	"slices"
	"strings"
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

// RunTurn answers with the last word of the prompt, and never ends when that is "hang".
func (a canaryAgent) RunTurn(ctx context.Context, req providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	word := req.Prompt[strings.LastIndex(req.Prompt, " ")+1:]
	if word == "hang" {
		<-ctx.Done()
		return providers.TurnResult{}, ctx.Err()
	}
	sink.OnAssistantDelta(word)
	return providers.TurnResult{LastText: word}, nil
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

func TestACanaryIsAskedAgainInTheSameSession(t *testing.T) {
	t.Setenv("KAJI_HOST", "")
	f, node, host := canaryHosts(t, canaryAgent{providers.NewMockProvider(), "agent"})
	id, answer, err := f.Ask(t.Context(), host, "agent", "Say one")
	if err != nil || answer != "one" {
		t.Fatalf("%q, %v", answer, err)
	}
	if answer, err = f.Again(t.Context(), host, id, "Say two"); err != nil || answer != "two" {
		t.Fatalf("%q, %v", answer, err)
	}
	if all, err := node.ListSessions(t.Context(), "", true); err != nil || len(all) != 1 || all[0].ID != id {
		t.Fatalf("sessions %+v, %v", all, err)
	}
	// The record is written a moment later.
	task, err := node.GetTask(t.Context(), id)
	for end := time.Now().Add(30 * time.Second); err != nil && time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		task, err = node.GetTask(t.Context(), id)
	}
	if err != nil || task.DispatchedBy.Kind != protocol.TaskByCanary || task.OnBoard() {
		t.Errorf("its task is %+v, %v", task, err)
	}

	// Who gives up on a turn that hangs knows its session and can end it.
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	first, asked := id, make(chan error, 1)
	go func() {
		var err error
		id, _, err = f.Ask(ctx, host, "agent", "Please hang")
		asked <- err
	}()
	for end := time.Now().Add(time.Minute); ; time.Sleep(20 * time.Millisecond) {
		all, err := node.ListSessions(t.Context(), "", true)
		if err != nil {
			t.Fatal(err)
		}
		if slices.ContainsFunc(all, func(s protocol.SessionSnapshot) bool {
			return s.ID != first && s.Status == protocol.SessionStatusRunning
		}) {
			break
		}
		if len(asked) > 0 || time.Now().After(end) {
			t.Fatalf("the turn does not run: %+v", all)
		}
	}
	cancel()
	if err := <-asked; err == nil {
		t.Fatal("a turn that hangs gave an answer")
	}
	if s, err := node.GetSession(t.Context(), id); err != nil || s.Status != protocol.SessionStatusRunning {
		t.Fatalf("%s is %s, %v", id, s.Status, err)
	}
	if err := f.Stop(t.Context(), host, id); err != nil {
		t.Fatal(err)
	}
	if res, err := node.WaitForFinish(t.Context(), id, 10_000); err != nil || res.TimedOut {
		t.Errorf("the turn goes on: %+v, %v", res, err)
	}
	if busy, err := node.DaemonBusy(t.Context()); err != nil || busy.Busy {
		t.Errorf("the host is busy: %+v, %v", busy, err)
	}
	if err := f.Stop(t.Context(), host, "se-nobody"); err != nil {
		t.Errorf("a session that is not there: %v", err)
	}
}
