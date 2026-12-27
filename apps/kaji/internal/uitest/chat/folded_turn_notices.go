//go:build !js

package chat

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	noticePrompt = "Look up the open orders"
	noticeText   = "The agent has no tools of the MCP server orders: connection refused"
	noticeReply  = "I could not reach the orders, so this is the list of last night."
)

// noticeTurns answers noticePrompt with a turn that meets a problem in its middle, and ends once finish lets it.
type noticeTurns struct {
	*providers.MockProvider
	finish chan struct{}
}

func (p noticeTurns) ID() string { return "notice-turns" }

func (p noticeTurns) Snapshot(ctx context.Context) protocol.ProviderSnapshotEntry {
	s := p.MockProvider.Snapshot(ctx)
	s.Provider, s.Label, s.Description = p.ID(), "Notice turns", ""
	s.Models[0].Provider = p.ID()
	return s
}

func (p noticeTurns) RunTurn(ctx context.Context, r providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	if r.Prompt != noticePrompt {
		return p.MockProvider.RunTurn(ctx, r, sink)
	}
	run := func(id, command string) {
		zero := 0
		d := protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: command, Output: "ok", ExitCode: &zero}
		sink.OnToolCallStart(r.TurnID+id, "Bash", &d)
		sink.OnToolCallUpdate(r.TurnID+id, protocol.ToolCallCompleted, &d)
	}
	run("a", "orders status")
	sink.OnNotice("warning", noticeText)
	sink.OnTodos([]protocol.TodoItem{
		{ID: "1", Content: "Ask the order service", Status: "completed"},
		{ID: "2", Content: "Read the list of last night", Status: "in_progress"},
		{ID: "3", Content: "Write the summary", Status: "pending"},
	})
	run("b", "cat orders.csv")
	select {
	case <-p.finish:
	case <-ctx.Done():
		return providers.TurnResult{}, ctx.Err()
	}
	sink.OnAssistantDelta(noticeReply)
	return providers.TurnResult{LastText: noticeReply}, nil
}

// FoldedTurnKeepsNotices covers a problem in the middle of a turn that still ends with a reply: the work of the turn folds, and what the session said about the problem stays on the screen.
func FoldedTurnKeepsNotices(t *testing.T) {
	finish := make(chan struct{})
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", Providers: []providers.Provider{noticeTurns{providers.NewMockProvider(), finish}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return fixture.RootOf(cx, state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true}))
	}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop), fixture.EnglishStorage(nil))
	app.WaitFor("id:welcome-start-demo", 3*time.Second)

	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	// A short neutral path keeps the machine's temp directory out of screenshots.
	dir, err := os.MkdirTemp("/tmp", "orders-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: dir, Title: "Orders", InitialSession: &protocol.SessionConfig{Provider: "notice-turns", Title: "Open orders"}, InitialPrompt: noticePrompt})
	if err != nil || res.Session == nil {
		t.Fatalf("create workspace: %v", err)
	}
	fixture.RevealRow(app, res.Workspace.ID)
	app.Press("id:ws-row-" + res.Workspace.ID)

	const chat = "id:session-conversation"
	app.WaitFor(chat+" >> text:Read the list of last night", 8*time.Second)
	app.WaitFor(chat+" >> text:"+noticeText, 3*time.Second)
	app.Settle()
	app.Screenshot("folded-turn-notices/01-running")

	select {
	case finish <- struct{}{}:
	case <-time.After(10 * time.Second):
		t.Fatal("the turn does not wait to finish")
	}
	app.WaitFor(chat+" >> text:"+noticeReply, 8*time.Second)
	app.WaitFor(chat+" >> id:turn-summary", 8*time.Second)
	app.WaitForGone(chat+" >> text:Read the list of last night", 3*time.Second)
	app.Settle()
	app.Screenshot("folded-turn-notices/02-folded")
	if n := len(app.Query(chat + " >> text:" + noticeText)); n != 1 {
		t.Fatalf("the notice shows %d times in the folded turn, want once", n)
	}
}
