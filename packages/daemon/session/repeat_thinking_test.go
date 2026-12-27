//go:build !js

package session

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestThinkingGuard(t *testing.T) {
	passage := "I should look at the config first. The config decides which backend is used, so the config comes first. "
	numbered := func(n int) string {
		var b strings.Builder
		for i := range n {
			fmt.Fprintf(&b, "Step %d: %s", i, passage)
		}
		return b.String()
	}
	for _, c := range []struct {
		name, text string
		stuck      bool
	}{
		{"one passage over and over", numbered(5) + strings.Repeat(passage, 60), true},
		{"a long passage over and over", strings.Repeat(numbered(20), 6), true},
		{"one letter", strings.Repeat("a", 8000), true},
		{"the same words with a new number", numbered(400), false},
		{"three copies of a long passage", strings.Repeat(numbered(40), 3), false},
		{"a few short copies", numbered(80) + strings.Repeat(passage, 10), false},
		{"repeated once, then went on", strings.Repeat(passage, 30) + numbered(300), false},
	} {
		t.Run(c.name, func(t *testing.T) {
			g, stuck := thinkingGuard{}, 0
			for s := c.text; s != ""; {
				n := min(37, len(s))
				if g.add(s[:n]) {
					stuck++
				}
				s = s[n:]
			}
			if want := map[bool]int{true: 1}[c.stuck]; stuck != want {
				t.Errorf("reported %d times, want %d", stuck, want)
			}
			if len(g.tail) > 2*thinkingTail+37 {
				t.Errorf("keeps %d bytes", len(g.tail))
			}
		})
	}

	g := thinkingGuard{}
	for range 20 {
		if g.add(strings.Repeat(passage, 20)) {
			t.Fatal("thinking before each of several calls counts together")
		}
		g.calledTool()
	}
}

// loopThinker thinks the same thing until its turn is stopped.
type loopThinker struct{ turnLimitProvider }

func (p *loopThinker) RunTurn(ctx context.Context, req providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	for range 200 {
		sink.OnReasoningDelta("Wait, let me check that once more before I answer the question about the build. ")
		select {
		case <-ctx.Done():
			return providers.TurnResult{}, ctx.Err()
		case <-time.After(time.Millisecond):
		}
	}
	sink.OnAssistantDelta("done")
	return providers.TurnResult{LastText: "done"}, nil
}

func TestTurnThatThinksInCirclesIsStopped(t *testing.T) {
	t.Parallel()
	for calls, want := range map[int]protocol.SessionStatus{20: protocol.SessionStatusError, 0: protocol.SessionStatusIdle} {
		mgr, _ := newRewindTestManager(t, &loopThinker{})
		mgr.limits.grace = time.Second
		mgr.SetLimitConfig(func() protocol.DaemonConfig { return protocol.DaemonConfig{TurnRepeatCalls: calls} })
		ag := createLimitSession(t, mgr, protocol.CreateSessionRequest{Prompt: "think"})
		snap, _ := mgr.Get(ag.ID)
		if snap.Status != want {
			t.Fatalf("with the guard at %d: status %s, want %s", calls, snap.Status, want)
		}
		if want != protocol.SessionStatusError {
			continue
		}
		found := false
		for _, r := range activeRows(t, mgr, ag.ID) {
			if r.Item.Type == protocol.TimelineError {
				found = true
				if r.Item.ErrorCode != protocol.ErrorCodeTurnRepeated || r.Item.Repeat != nil || !strings.Contains(r.Item.Text, "while thinking") {
					t.Errorf("error row %+v", r.Item)
				}
			}
		}
		if !found {
			t.Error("no error row")
		}
	}
}
