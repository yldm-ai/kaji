//go:build !js

package session

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// lateToolProvider starts a command, waits, and passes on another word about it once its turn is over.
type lateToolProvider struct {
	*stallProvider
	sinks chan providers.EventSink
}

func (p lateToolProvider) RunTurn(ctx context.Context, req providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	if !strings.Contains(req.Prompt, "work") {
		return p.stallProvider.RunTurn(ctx, req, sink)
	}
	sink.OnAssistantDelta("Looking.")
	sink.OnToolCallStart("call-1", "Bash", &protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: "tail -f build.log"})
	p.sinks <- sink
	if strings.Contains(req.Prompt, "fail") {
		return providers.TurnResult{}, errors.New("the harness went away")
	}
	<-ctx.Done()
	return providers.TurnResult{}, ctx.Err()
}

func interruptedRows(rows []protocol.TimelineRow) []protocol.TimelineRow {
	var out []protocol.TimelineRow
	for _, r := range rows {
		if r.Item.Type == protocol.TimelineTurnInterrupted {
			out = append(out, r)
		}
	}
	return out
}

func TestTurnCutShortSettlesItsRows(t *testing.T) {
	for _, tc := range []struct {
		name, prompt string
		end          func(t *testing.T, mgr *Manager, sessionID string)
		row          bool
	}{
		{"stopped by the user", "work", func(t *testing.T, mgr *Manager, sessionID string) {
			if err := mgr.Abort(sessionID); err != nil {
				t.Fatal(err)
			}
		}, true},
		{"interrupted for a queued message", "work", func(t *testing.T, mgr *Manager, sessionID string) {
			snap, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: sessionID, Text: "next"})
			if err != nil || len(snap.QueuedMessages) != 1 {
				t.Fatalf("queue %d, %v", len(snap.QueuedMessages), err)
			}
			if _, err := mgr.PromoteQueuedMessageNow(sessionID, snap.QueuedMessages[0].ID); err != nil {
				t.Fatal(err)
			}
		}, false},
		{"failed", "work and fail", func(*testing.T, *Manager, string) {}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prov := lateToolProvider{newStallProvider(false), make(chan providers.EventSink, 1)}
			mgr, _ := newRewindTestManager(t, prov)
			ag := createStallSession(t, mgr)
			send(t, mgr, protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: tc.prompt})
			sink := <-prov.sinks
			tc.end(t, mgr, ag.ID)
			waitTurnFinished(t, mgr, ag.ID)
			requireToolsSettled(t, mgr, ag.ID)

			// The harness can still report on the command, start another and say something.
			sink.OnToolCallUpdate("call-1", protocol.ToolCallRunning, nil)
			sink.OnToolCallStart("call-2", "Bash", nil)
			sink.OnAssistantDelta("One more thing.")
			requireToolsSettled(t, mgr, ag.ID)
			rows := activeRows(t, mgr, ag.ID)
			for _, r := range rows {
				if r.Item.Streaming {
					t.Fatalf("%q still streams", r.Item.Text)
				}
			}

			got := interruptedRows(rows)
			if !tc.row {
				if len(got) != 0 {
					t.Fatalf("got %+v, want no row", got)
				}
				return
			}
			if len(got) != 1 {
				t.Fatalf("got %d rows, want 1", len(got))
			}
			if it := got[0].Item; it.Interrupted != protocol.TurnInterruptedStopped || it.Text != "Stopped after 1s" || it.TurnID == "" {
				t.Fatalf("row = %+v", it)
			}
		})
	}
}

// Whoever asks for the end of a turn that just failed gets it once the conversation says so, not while its command still reads as running.
func TestWaitersGetAFailedTurnOnceItIsWrittenDown(t *testing.T) {
	prov := lateToolProvider{newStallProvider(false), make(chan providers.EventSink, 1)}
	mgr, _ := newRewindTestManager(t, prov)
	ag := createStallSession(t, mgr)
	ending, goOn := make(chan struct{}), make(chan struct{})
	defer mgr.Subscribe("test", Listener{OnStreamEvent: func(ev protocol.SessionStreamEvent) {
		if ev.Row != nil && ev.Row.Item.ToolStatus == protocol.ToolCallCanceled {
			close(ending)
			<-goOn
		}
	}})()
	send(t, mgr, protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "work and fail"})
	<-prov.sinks
	<-ending
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	res, err := mgr.WaitForFinish(ctx, ag.ID)
	close(goOn)
	if err != nil || !res.TimedOut {
		t.Fatalf("got the end of a turn whose error is not in the conversation yet: %+v, %v", res, err)
	}
	waitTurnFinished(t, mgr, ag.ID)
	rows := activeRows(t, mgr, ag.ID)
	if last := rows[len(rows)-1].Item; last.Type != protocol.TimelineError {
		t.Fatalf("the conversation ends with %+v, want the error", last)
	}
}

// cutAgent saves an agent as a daemon leaves it that goes away in the middle of a turn: a command runs, a reply arrives, and a question waits. The turn's rows are a minute apart from its start.
func cutAgent(t *testing.T, st *store.Store, labels map[string]string) protocol.SessionSnapshot {
	t.Helper()
	started := time.Now().Add(-time.Minute).UTC()
	snap, err := st.SaveSession(protocol.SessionSnapshot{
		ID: "ag-1", WorkspaceID: "ws-1", Cwd: t.TempDir(), Provider: "demo", Labels: labels,
		Status: protocol.SessionStatusRunning, ActiveTurnID: "turn-1", TurnStartedAt: &started,
		PendingQuestions:  []protocol.SessionQuestionRequest{{ID: "q-1", SessionID: "ag-1", Title: "Which one?"}},
		AttentionRequired: true, AttentionReason: "question:q-1", AttentionTimestamp: &started,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range []protocol.TimelineItem{
		{Type: protocol.TimelineUserMessage, Text: "long work"},
		{Type: protocol.TimelineToolCall, CallID: "c1", ToolName: "Bash", ToolStatus: protocol.ToolCallRunning},
		{Type: protocol.TimelineToolCall, CallID: "c2", ToolName: "Bash", ToolStatus: protocol.ToolCallWaiting},
		{Type: protocol.TimelineAssistantMessage, Text: "I am", Streaming: true},
	} {
		it.TurnID = "turn-1"
		if _, err := st.AppendTimelineRow(snap.ID, snap.Epoch, it); err != nil {
			t.Fatal(err)
		}
	}
	return snap
}

func TestCrashSettlesTheTurnItCut(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ag := cutAgent(t, st, nil)
	for _, start := range []string{"the first start", "the second start"} {
		mgr, err := NewManager(st, providers.NewRegistry(protocol.DaemonConfig{}))
		if err != nil {
			t.Fatal(err)
		}
		snap, _ := mgr.Get(ag.ID)
		if snap.Status != protocol.SessionStatusIdle || protocol.SessionNeedsInput(snap) || !snap.AttentionRequired || snap.AttentionReason != protocol.AttentionError {
			t.Fatalf("%s: status %s, questions %d, attention %v %q", start, snap.Status, len(snap.PendingQuestions), snap.AttentionRequired, snap.AttentionReason)
		}
		rows := activeRows(t, mgr, ag.ID)
		for _, r := range rows {
			if r.Item.Streaming || unfinishedTool(r.Item.ToolStatus) {
				t.Fatalf("%s: row %d still runs", start, r.Sequence)
			}
		}
		got := interruptedRows(rows)
		if len(got) != 1 || got[0].Sequence != rows[len(rows)-1].Sequence || got[0].Sequence != snap.LastSequence {
			t.Fatalf("%s: %d rows say the turn was cut, want one at the end", start, len(got))
		}
		if it := got[0].Item; it.Interrupted != protocol.TurnInterruptedDaemonExit || it.TurnDurationMs < 59_000 || it.TurnDurationMs > 70_000 {
			t.Fatalf("%s: row = %+v", start, it)
		}
	}
}

// A turn that is reported or continued some other way gets no row or no attention of its own.
func TestCrashStaysQuietWhereSomethingElseTells(t *testing.T) {
	for _, tc := range []struct {
		name      string
		labels    map[string]string
		rows      int
		attention bool
	}{
		{"the daemon continues it", map[string]string{resumeOnStartupLabel: "true"}, 0, false},
		{"studio starts it again", map[string]string{"kaji.bot_role": "studio"}, 0, false},
		{"its scheduled run is recorded as interrupted", map[string]string{protocol.LabelScheduleRun: "run-1"}, 1, false},
		{"its scheduled run was over", map[string]string{protocol.LabelScheduleRun: "run-0"}, 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st, err := store.Open(":memory:")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = st.Close() })
			if _, err := st.SaveSchedule(protocol.Schedule{ID: "s"}); err != nil {
				t.Fatal(err)
			}
			for id, status := range map[string]string{"run-0": protocol.ScheduleRunCompleted, "run-1": protocol.ScheduleRunRunning} {
				if err := st.SaveScheduleRun(protocol.ScheduleRun{ID: id, ScheduleID: "s", Status: status}); err != nil {
					t.Fatal(err)
				}
			}
			ag := cutAgent(t, st, tc.labels)
			mgr, err := NewManager(st, providers.NewRegistry(protocol.DaemonConfig{}))
			if err != nil {
				t.Fatal(err)
			}
			snap, _ := mgr.Get(ag.ID)
			if cut := mgr.TakeCutTurns(); len(cut) != tc.rows || len(mgr.TakeCutTurns()) != 0 {
				t.Fatalf("%d turns are over", len(cut))
			}
			rows := activeRows(t, mgr, ag.ID)
			if n := len(interruptedRows(rows)); n != tc.rows || snap.AttentionRequired != tc.attention || protocol.SessionNeedsInput(snap) {
				t.Fatalf("%d rows, attention %v %q", n, snap.AttentionRequired, snap.AttentionReason)
			}
			if unfinishedTool(rows[1].Item.ToolStatus) {
				t.Fatal("the command still runs")
			}
			act, err := mgr.ReadActivity(context.Background(), protocol.SessionActivityRequest{SessionID: ag.ID}, false)
			if err != nil {
				t.Fatal(err)
			}
			if told := strings.Contains(act.Content, "[Interrupted] Kaji quit unexpectedly"); told != (tc.rows > 0) {
				t.Fatalf("an agent that reads this one is told: %v\n%s", told, act.Content)
			}
		})
	}
}

// A turn that goes on in a worker is left as it is.
func TestSurvivingTurnIsNotSettled(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ag := cutAgent(t, st, nil)
	host := survivingTurn{turnID: "turn-1", end: make(chan struct{})}
	mgr, err := NewManager(st, providers.NewRegistryWithSessions(protocol.DaemonConfig{}, "", host))
	if err != nil {
		t.Fatal(err)
	}
	snap, _ := mgr.Get(ag.ID)
	rows := activeRows(t, mgr, ag.ID)
	if snap.Status != protocol.SessionStatusRunning || len(interruptedRows(rows)) != 0 || rows[1].Item.ToolStatus != protocol.ToolCallRunning || !rows[3].Item.Streaming {
		t.Fatalf("status %s, rows %+v", snap.Status, rows)
	}
}

// Whoever waits for a session in the next daemon hears that its last turn was cut, not an empty answer.
func TestWaitTellsOfACutTurnInTheNextDaemon(t *testing.T) {
	mgr, st := newRewindTestManager(t, &recordingProvider{id: "alpha"})
	cut := runTurns(t, mgr, "alpha", "one")
	whole := runTurns(t, mgr, "alpha", "one")
	for _, item := range []protocol.TimelineItem{{Type: protocol.TimelineUserMessage, ID: "msg-2", TurnID: "turn-2", Text: "two"}, interruptedItem("turn-2", protocol.TurnInterruptedDaemonExit, 0)} {
		if _, err := st.AppendTimelineRow(cut.ID, cut.Epoch, item); err != nil {
			t.Fatal(err)
		}
	}
	next, err := NewManager(st, mgr.registry)
	if err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]bool{cut.ID: true, whole.ID: false} {
		if res, err := next.WaitForQueuedMessage(t.Context(), id, ""); err != nil || res.Canceled != want || want && res.LastMessage != "" {
			t.Errorf("canceled %v with %q, %v; want %v", res.Canceled, res.LastMessage, err, want)
		}
	}
}

// A wait that runs out before the next daemon goes on with the turn is no answer: the session only looks idle.
func TestWaitThatEndsBeforeTheTurnGoesOn(t *testing.T) {
	mgr, _ := newRewindTestManager(t, &recordingProvider{id: "alpha"})
	ag := runTurns(t, mgr, "alpha", "one")
	la, _ := mgr.lookup(ag.ID)
	la.continues = &continuation{done: make(chan struct{})}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if res, err := mgr.WaitForQueuedMessage(ctx, ag.ID, ""); err != nil || !res.TimedOut || res.Session.ID != ag.ID {
		t.Errorf("timed out %v for %q, %v", res.TimedOut, res.Session.ID, err)
	}
}

// A message sent now stops the running turn to go on in its place, so whoever waits for the session gets the answer to it. A stop ends the wait also while messages are queued.
func TestWaitersFollowAMessageSentNow(t *testing.T) {
	for _, tc := range []struct {
		name     string
		cut      func(mgr *Manager, id string) error
		canceled bool
	}{
		{"sent now from the queue", func(mgr *Manager, id string) error {
			snap, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: id, Text: "next"})
			if err == nil {
				_, err = mgr.PromoteQueuedMessageNow(id, snap.QueuedMessages[0].ID)
			}
			return err
		}, false},
		{"sent to interrupt", func(mgr *Manager, id string) error {
			_, err := mgr.interruptWith(protocol.SendSessionMessageRequest{SessionID: id, Text: "next"}, "", nil)
			return err
		}, false},
		{"stopped with a queue", func(mgr *Manager, id string) error {
			if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: id, Text: "next"}); err != nil {
				return err
			}
			return mgr.Abort(id)
		}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prov := lateToolProvider{newStallProvider(false), make(chan providers.EventSink, 1)}
			mgr, _ := newRewindTestManager(t, prov)
			ag := createStallSession(t, mgr)
			send(t, mgr, protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "work"})
			<-prov.sinks
			la, _ := mgr.lookup(ag.ID)
			la.mu.Lock()
			first := la.snap.ActiveTurnID
			la.mu.Unlock()

			waits := map[string]func(context.Context, string) (protocol.WaitForFinishResponse, error){
				"WaitForFinish": mgr.WaitForFinish,
				"WaitForWork":   mgr.WaitForWork,
				"WaitForQueuedMessage": func(ctx context.Context, id string) (protocol.WaitForFinishResponse, error) {
					return mgr.WaitForQueuedMessage(ctx, id, "")
				},
			}
			type end struct {
				name string
				res  protocol.WaitForFinishResponse
				err  error
			}
			ends := make(chan end, len(waits))
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			for name, wait := range waits {
				go func() {
					res, err := wait(ctx, ag.ID)
					ends <- end{name, res, err}
				}()
			}
			waitFor(t, "the waits to begin", func() bool {
				la.mu.Lock()
				defer la.mu.Unlock()
				return len(la.finishChans) == len(waits)
			})
			if err := tc.cut(mgr, ag.ID); err != nil {
				t.Fatal(err)
			}
			for range waits {
				e := <-ends
				if e.err != nil || e.res.TimedOut || e.res.Canceled != tc.canceled || (e.res.TurnID == first) != tc.canceled {
					t.Errorf("%s = canceled %v, timed out %v, turn %q after %q, %v", e.name, e.res.Canceled, e.res.TimedOut, e.res.TurnID, first, e.err)
				}
			}
		})
	}
}
