//go:build !js

package session

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// workOf returns the session's Work without its times, which a test cannot know.
func workOf(t *testing.T, mgr *Manager, id string) protocol.SessionWork {
	t.Helper()
	snap, _ := mgr.Get(id)
	if snap.Work == nil {
		t.Fatal("the session has no work summary")
	}
	w := *snap.Work.Clone()
	w.Total.DurationMs = 0
	if w.Last != nil {
		w.Last.DurationMs = 0
	}
	return w
}

func TestSessionSumsUpItsTurns(t *testing.T) {
	mgr, _ := newRetryManager(t, 5,
		retryTry{tool: "one", cost: 1, err: errOverloaded}, retryTry{tool: "two", cost: 0.5, say: "Done."},
		retryTry{cost: 0.25, say: "Again."},
		retryTry{say: "For free?"})
	ag := createLimitSession(t, mgr, protocol.CreateSessionRequest{Prompt: "fix it"})

	first := protocol.WorkSummary{ToolCalls: 2, InputTokens: 200, OutputTokens: 20, CostUSD: 1.5}
	if w := workOf(t, mgr, ag.ID); !w.Equal(&protocol.SessionWork{Turns: 1, Last: &first, Total: first}) {
		t.Fatalf("after a turn of two tries: %+v, last %+v", w, w.Last)
	}
	for _, r := range activeRows(t, mgr, ag.ID) {
		if r.Item.Type == protocol.TimelineAssistantMessage && r.Item.TurnToolCalls != 2 {
			t.Errorf("the reply tells of %d tool calls", r.Item.TurnToolCalls)
		}
	}

	send(t, mgr, protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "and now?"})
	waitTurnFinished(t, mgr, ag.ID)
	second := protocol.WorkSummary{InputTokens: 100, OutputTokens: 10, CostUSD: 0.25}
	total := protocol.WorkSummary{ToolCalls: 2, InputTokens: 300, OutputTokens: 30, CostUSD: 1.75}
	if w := workOf(t, mgr, ag.ID); !w.Equal(&protocol.SessionWork{Turns: 2, Last: &second, Total: total}) {
		t.Fatalf("after two turns: %+v, last %+v", w, w.Last)
	}

	// The agent told no cost, which must not read as a turn for free.
	send(t, mgr, protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "once more"})
	waitTurnFinished(t, mgr, ag.ID)
	if w := workOf(t, mgr, ag.ID); !w.Last.CostUnknown || w.Last.CostUSD != 0 || !w.Total.CostUnknown || w.Total.CostUSD != 1.75 {
		t.Fatalf("after a turn of unknown cost: %+v, last %+v", w, w.Last)
	}
}

func TestSessionFromBeforeTheCountIsPartial(t *testing.T) {
	mgr, _ := newRetryManager(t, 0, retryTry{cost: 1, say: "Done."})
	ag := createLimitSession(t, mgr, protocol.CreateSessionRequest{Prompt: "fix it"})
	la, _ := mgr.lookup(ag.ID)
	la.mu.Lock()
	la.snap.Work = nil
	la.mu.Unlock()
	send(t, mgr, protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "and now?"})
	waitTurnFinished(t, mgr, ag.ID)
	if w := workOf(t, mgr, ag.ID); !w.Partial || w.Turns != 1 {
		t.Fatalf("work = %+v", w)
	}
}
