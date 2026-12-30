//go:build !js

package session

import (
	"context"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// quietProvider answers "report" and does "tidy" without a word.
type quietProvider struct{ providers.Provider }

func (quietProvider) ID() string { return "quiet-test" }

func (p quietProvider) Snapshot(ctx context.Context) protocol.ProviderSnapshotEntry {
	s := p.Provider.Snapshot(ctx)
	s.Provider = "quiet-test"
	return s
}

func (quietProvider) RunTurn(_ context.Context, req providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	if req.Prompt == "report" {
		sink.OnAssistantDelta("All tests pass.")
	}
	return providers.TurnResult{}, nil
}

// A turn that ends without a word is not reported with the words of the turn before.
func TestAFinishIsReportedWithTheReplyOfItsTurn(t *testing.T) {
	mgr, _ := newRewindTestManager(t, quietProvider{providers.NewMockProvider()})
	ends := make(chan AttentionSignal, 4)
	mgr.Subscribe("watch", Listener{OnAttention: func(sig AttentionSignal) { ends <- sig }})
	ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "quiet-test"}, Prompt: "report"})
	if err != nil {
		t.Fatal(err)
	}
	next := func() string {
		select {
		case sig := <-ends:
			if sig.TurnID == "" {
				t.Fatal("the finish names no turn")
			}
			return mgr.TurnReply(ag.ID, sig.TurnID)
		case <-time.After(10 * time.Second):
			t.Fatal("no finish")
			return ""
		}
	}
	if got := next(); got != "All tests pass." {
		t.Fatalf("first reply = %q", got)
	}
	if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "tidy"}); err != nil {
		t.Fatal(err)
	}
	if got := next(); got != "" {
		t.Fatalf("the quiet turn is reported with %q", got)
	}
}
