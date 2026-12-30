//go:build !js

package session

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/daemon/system/secrets"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// streamProbe is a running turn whose provider is the test, with everything it sent to the clients.
type streamProbe struct {
	t      *testing.T
	mgr    *Manager
	sink   *managerSink
	events []protocol.SessionStreamEvent
}

func newStreamProbe(t *testing.T) *streamProbe {
	t.Helper()
	mgr, _, _ := newOrchestrationManager(t)
	ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "scripted"}})
	if err != nil {
		t.Fatal(err)
	}
	p := &streamProbe{t: t, mgr: mgr}
	t.Cleanup(mgr.Subscribe("probe", Listener{OnStreamEvent: func(ev protocol.SessionStreamEvent) { p.events = append(p.events, ev) }}))
	la, _ := mgr.lookup(ag.ID)
	p.sink = mgr.newSink(la, ag, "turn-1")
	return p
}

// stored returns the text of each row as the database has it.
func (p *streamProbe) stored() []string {
	p.t.Helper()
	rows, _, _, err := p.mgr.store.FetchTimeline(p.sink.sessionID, 0, 100, false)
	if err != nil {
		p.t.Fatal(err)
	}
	var out []string
	for _, r := range rows {
		out = append(out, r.Item.Text+r.Item.ToolName)
	}
	return out
}

func (p *streamProbe) deltas() string {
	var b strings.Builder
	for _, ev := range p.events {
		b.WriteString(ev.Delta)
	}
	return b.String()
}

func TestLongReplyIsSentAndSavedAtAPace(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newStreamProbe(t)
		var want strings.Builder
		saves, last := 0, ""
		for i := range 2500 {
			piece := fmt.Sprintf("%03d ", i%1000)
			want.WriteString(piece)
			p.sink.OnAssistantDelta(piece)
			if got := strings.Join(p.stored(), "|"); got != last {
				saves, last = saves+1, got
			}
			time.Sleep(2 * time.Millisecond)
		}
		p.sink.finalize(1, "m", nil)
		// The reply took five seconds.
		t.Logf("%d saves and %d broadcasts", saves, len(p.events))
		if saves > 12 || len(p.events) > 130 {
			t.Fatalf("%d saves and %d broadcasts", saves, len(p.events))
		}
		if got := p.deltas(); got != want.String() {
			t.Fatalf("the pieces sent do not add up to the reply: %d of %d bytes", len(got), want.Len())
		}
		if got := p.events[len(p.events)-1].Row.Item; got.Text != want.String() || got.Streaming {
			t.Fatalf("last row sent: %d of %d bytes, streaming %v", len(got.Text), want.Len(), got.Streaming)
		}
		if got := p.stored(); len(got) != 1 || got[0] != want.String() {
			t.Fatalf("saved %d rows", len(got))
		}
	})
}

func TestTextHeldBackArrivesWithoutMoreOfIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newStreamProbe(t)
		p.sink.OnAssistantDelta("Hel")
		if p.deltas() != "Hel" || p.stored()[0] != "Hel" {
			t.Fatalf("the first piece must not wait: sent %q, saved %q", p.deltas(), p.stored())
		}
		p.sink.OnAssistantDelta("lo")
		time.Sleep(textSendInterval)
		synctest.Wait()
		if p.deltas() != "Hello" {
			t.Fatalf("sent %q", p.deltas())
		}
		time.Sleep(textSaveInterval)
		synctest.Wait()
		if got := p.stored(); got[0] != "Hello" {
			t.Fatalf("saved %q", got)
		}
		if len(p.events) != 2 {
			t.Fatalf("%d broadcasts", len(p.events))
		}
	})
}

// Whatever follows a piece of text finds all of it sent and saved.
func TestTextIsPassedOnBeforeWhatFollowsIt(t *testing.T) {
	for name, follow := range map[string]func(p *streamProbe){
		"tool":       func(p *streamProbe) { p.sink.OnToolCallStart("c-1", "Bash", nil) },
		"todos":      func(p *streamProbe) { p.sink.OnTodos([]protocol.TodoItem{{ID: "1"}}) },
		"notice":     func(p *streamProbe) { p.sink.OnNotice("info", "note") },
		"compaction": func(p *streamProbe) { p.sink.OnCompaction(protocol.CompactionDetail{}) },
		"reasoning":  func(p *streamProbe) { p.sink.OnReasoningDelta("why") },
		"end":        func(p *streamProbe) { p.sink.finalize(1, "m", nil) },
		"new daemon": func(p *streamProbe) { p.sink.leave() },
		"page": func(p *streamProbe) {
			_, _ = p.mgr.FetchTimeline(protocol.FetchTimelineRequest{SessionID: p.sink.sessionID})
		},
		"shutdown": func(p *streamProbe) { p.mgr.SaveText() },
		"question": func(p *streamProbe) {
			snap, _ := p.mgr.Get(p.sink.sessionID)
			req := p.mgr.turnRequest(p.sink.la, snap, "", nil, "turn-1", p.sink)
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			_, _ = req.AskQuestion(ctx, protocol.SessionQuestionRequest{})
		},
		"permission": func(p *streamProbe) {
			snap, _ := p.mgr.Get(p.sink.sessionID)
			req := p.mgr.turnRequest(p.sink.la, snap, "", nil, "turn-1", p.sink)
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			_, _ = req.AskPermission(ctx, protocol.SessionPermissionRequest{ToolName: "Bash"})
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p := newStreamProbe(t)
				p.sink.OnAssistantDelta("Hel")
				p.sink.OnAssistantDelta("lo")
				follow(p)
				if got := p.stored(); got[0] != "Hello" {
					t.Fatalf("saved %q", got)
				}
				if len(p.events) < 2 || p.events[1].Row.Item.Text != "Hello" || p.events[1].Delta != "lo" {
					t.Fatalf("the text must be the next thing sent: %+v", p.events)
				}
			})
		})
	}
}

func TestTextAndToolsKeepTheirOrder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newStreamProbe(t)
		p.sink.OnReasoningDelta("think ")
		p.sink.OnReasoningDelta("hard")
		p.sink.OnAssistantDelta("one ")
		p.sink.OnAssistantDelta("two")
		p.sink.OnToolCallStart("c-1", "Bash", nil)
		p.sink.OnAssistantDelta("three ")
		p.sink.OnAssistantDelta("four")
		p.sink.finalize(1, "m", nil)
		if got := strings.Join(p.stored(), "|"); got != "think hard|one two|Bash|three four" {
			t.Fatalf("saved %q", got)
		}
		if got := p.deltas(); got != "think hardone twothree four" {
			t.Fatalf("sent %q", got)
		}
		settled := false
		for _, ev := range p.events {
			settled = settled || ev.Row.Item.Type == protocol.TimelineReasoning && !ev.Row.Item.Streaming
		}
		if !settled {
			t.Fatal("the clients never learn that the reasoning ended")
		}
	})
}

// The previous daemon was killed before it saved the end of the text. Its worker tells the turn from the start again.
func TestResumedTurnCompletesTextThatWasNotSaved(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newStreamProbe(t)
		p.sink.OnAssistantDelta("Hel")
		rows, err := p.mgr.store.TurnRows(p.sink.sessionID, "turn-1")
		if err != nil {
			t.Fatal(err)
		}
		snap, _ := p.mgr.Get(p.sink.sessionID)
		next := p.mgr.newSink(p.sink.la, snap, "turn-1")
		next.resume(rows)
		p.events = nil
		next.OnAssistantDelta("Hello")
		next.OnAssistantDelta(" wor")
		next.OnAssistantDelta("ld")
		next.finalize(1, "m", nil)
		if got := p.stored(); len(got) != 1 || got[0] != "Hello world" {
			t.Fatalf("saved %q", got)
		}
		if got := p.deltas(); got != "lo world" {
			t.Fatalf("sent %q after what the clients had", got)
		}
	})
}

// A compaction the agent did by itself shows in its turn and counts, once, also when the next daemon hears of it again.
func TestAgentsOwnCompactionIsRecordedOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newStreamProbe(t)
		done := protocol.CompactionDetail{Trigger: protocol.CompactionAuto, BeforeTokens: 182000, AfterTokens: 31000}
		p.sink.OnAssistantDelta("Half of it is done.")
		p.sink.OnCompaction(done)
		rows, err := p.mgr.store.TurnRows(p.sink.sessionID, "turn-1")
		if err != nil {
			t.Fatal(err)
		}
		snap, _ := p.mgr.Get(p.sink.sessionID)
		if len(rows) != 2 || rows[1].Item.Type != protocol.TimelineCompaction || *rows[1].Item.Compaction != done || snap.CompactionCount != 1 || snap.LastSequence != rows[1].Sequence {
			t.Fatalf("rows %+v, %d compactions up to row %d", rows, snap.CompactionCount, snap.LastSequence)
		}

		next := p.mgr.newSink(p.sink.la, snap, "turn-1")
		next.resume(rows)
		next.OnAssistantDelta("Half of it is done.")
		next.OnCompaction(done)
		if again, _ := p.mgr.Get(p.sink.sessionID); len(p.stored()) != 2 || again.CompactionCount != 1 {
			t.Fatalf("%d rows and %d compactions after a restart", len(p.stored()), again.CompactionCount)
		}
		next.OnCompaction(done)
		if again, _ := p.mgr.Get(p.sink.sessionID); len(p.stored()) != 3 || again.CompactionCount != 2 {
			t.Fatalf("%d rows and %d compactions after the second one", len(p.stored()), again.CompactionCount)
		}
	})
}

// A compaction the agent begins has one row, which stays open until it ends, however it ends.
func TestAgentsOwnCompactionEndsItsRow(t *testing.T) {
	compacted := protocol.CompactionDetail{Trigger: protocol.CompactionAuto, BeforeTokens: 99500, AfterTokens: 1343, Kept: "The callers are renamed."}
	failed := protocol.CompactionDetail{Trigger: protocol.CompactionAuto, Error: "overloaded"}
	canceled := protocol.CompactionDetail{Trigger: protocol.CompactionAuto, Canceled: true}
	for name, tc := range map[string]struct {
		end   func(s *managerSink)
		want  protocol.CompactionDetail
		count int
	}{
		"compacted":            {func(s *managerSink) { s.OnCompaction(compacted) }, compacted, 1},
		"failed":               {func(s *managerSink) { s.OnCompaction(failed) }, failed, 0},
		"stopped by the agent": {func(s *managerSink) { s.OnCompaction(canceled) }, canceled, 0},
		"the turn ended":       {func(s *managerSink) { s.finalize(1, "m", nil) }, canceled, 0},
	} {
		for _, restarted := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, restarted %v", name, restarted), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					p := newStreamProbe(t)
					sink := p.sink
					rows := func() []protocol.TimelineRow {
						t.Helper()
						rows, err := p.mgr.store.TurnRows(sink.sessionID, "turn-1")
						if err != nil {
							t.Fatal(err)
						}
						return rows
					}
					sink.OnCompactionStart()
					if got := rows(); len(got) != 1 || got[0].Item.Type != protocol.TimelineCompaction || !got[0].Item.Streaming {
						t.Fatalf("the compaction in progress shows as %+v", got)
					}
					if restarted {
						sink.leave()
						snap, _ := p.mgr.Get(sink.sessionID)
						sink = p.mgr.newSink(p.sink.la, snap, "turn-1")
						sink.resume(rows())
						sink.OnCompactionStart()
					}
					time.Sleep(4 * time.Second)
					tc.end(sink)
					want := tc.want
					want.DurationMs = 4000
					got := rows()
					if len(got) != 1 || got[0].Item.Streaming || *got[0].Item.Compaction != want {
						t.Fatalf("the ended compaction shows as %+v, want %+v", got, want)
					}
					if last := p.events[len(p.events)-1]; last.Row == nil || last.Row.Item.Streaming || *last.Row.Item.Compaction != want {
						t.Fatalf("clients saw %+v last", last)
					}
					if snap, _ := p.mgr.Get(sink.sessionID); snap.CompactionCount != tc.count {
						t.Fatalf("%d compactions, want %d", snap.CompactionCount, tc.count)
					}
					if !restarted {
						return
					}
					// The next daemon hears all of it again.
					snap, _ := p.mgr.Get(sink.sessionID)
					again := p.mgr.newSink(p.sink.la, snap, "turn-1")
					again.resume(got)
					again.OnCompactionStart()
					tc.end(again)
					if snap, _ := p.mgr.Get(sink.sessionID); len(rows()) != 1 || *rows()[0].Item.Compaction != want || snap.CompactionCount != tc.count {
						t.Fatalf("%d rows and %d compactions when it was told again", len(rows()), snap.CompactionCount)
					}
				})
			})
		}
	}
}

// What an agent wrote down for itself can quote a secret, like any other text of it.
func TestSecretInACompactionsSummaryStaysMasked(t *testing.T) {
	const value = "tok-1234567890"
	want := "use " + protocol.RedactedMarker("API_TOKEN") + " now"
	kept := protocol.CompactionDetail{Trigger: protocol.CompactionAuto, Kept: "use " + value + " now"}
	for name, end := range map[string]func(p *streamProbe){
		"told at the end": func(p *streamProbe) { p.sink.OnCompaction(kept) },
		"told when begun": func(p *streamProbe) { p.sink.OnCompactionStart(); p.sink.OnCompaction(kept) },
		"asked for by you": func(p *streamProbe) {
			p.sink.OnCompactionStart()
			p.sink.la.mu.Lock()
			p.sink.la.snap.ActiveTurnID = "turn-1"
			p.sink.la.mu.Unlock()
			p.mgr.finishCompaction(p.sink.la, "turn-1", *p.sink.compacting, time.Now(), &providers.TurnResult{Compaction: &kept}, nil)
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p := newStreamProbe(t)
				p.mgr.SetSecretSource(briefSecrets{"API_TOKEN": value})
				p.sink.red = p.mgr.redactorFor(protocol.SessionSnapshot{})
				end(p)
				rows, err := p.mgr.store.TurnRows(p.sink.sessionID, "turn-1")
				if err != nil || len(rows) != 1 || rows[0].Item.Compaction.Kept != want {
					t.Fatalf("saved %+v, %v, want the summary %q", rows, err, want)
				}
				for _, ev := range p.events {
					if ev.Row != nil && ev.Row.Item.Compaction != nil && strings.Contains(ev.Row.Item.Compaction.Kept, value) {
						t.Fatalf("sent %+v", ev.Row.Item.Compaction)
					}
				}
			})
		})
	}
}

func TestSecretSplitAcrossPiecesStaysMasked(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const value = "tok-1234567890"
		p := newStreamProbe(t)
		p.sink.red = secrets.NewRedactor(map[string]string{"API_TOKEN": value})
		for _, piece := range []string{"use tok-12", "34567", "890 now"} {
			p.sink.OnAssistantDelta(piece)
			time.Sleep(textSaveInterval)
			synctest.Wait()
			if got := strings.Join(p.stored(), "") + p.deltas(); strings.Contains(got, "tok-") {
				t.Fatalf("the start of the secret got out: %q", got)
			}
		}
		p.sink.finalize(1, "m", nil)
		if want := "use " + protocol.RedactedMarker("API_TOKEN") + " now"; p.stored()[0] != want || p.deltas() != want {
			t.Fatalf("saved %q, sent %q, want %q", p.stored(), p.deltas(), want)
		}
	})
}
