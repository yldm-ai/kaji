//go:build !js

package session

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// heldProvider holds every turn and compaction until release has a value or is closed, and records the sessions it was told to close.
type heldProvider struct {
	recordingProvider
	started chan struct{}
	release chan struct{}
	// ending runs in a turn right before it ends by itself.
	ending func(req providers.TurnRequest)

	closeMu sync.Mutex
	closed  []string
}

func newHeldProvider(id string) *heldProvider {
	return &heldProvider{recordingProvider: recordingProvider{id: id}, started: make(chan struct{}, 8), release: make(chan struct{}, 8)}
}

func (p *heldProvider) Capabilities() protocol.AgentCapabilityFlags {
	return protocol.AgentCapabilityFlags{SupportsSessionPersistence: true, SupportsCompaction: true}
}

func (p *heldProvider) RunTurn(ctx context.Context, req providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	p.started <- struct{}{}
	<-p.release
	res, err := p.recordingProvider.RunTurn(ctx, req, sink)
	if p.ending != nil {
		p.ending(req)
	}
	return res, err
}

func (p *heldProvider) Compact(_ context.Context, req providers.CompactRequest, _ providers.EventSink) (providers.TurnResult, error) {
	p.started <- struct{}{}
	<-p.release
	return providers.TurnResult{Persistence: req.Resume}, nil
}

func (p *heldProvider) CloseSession(sessionID string) {
	p.closeMu.Lock()
	defer p.closeMu.Unlock()
	p.closed = append(p.closed, sessionID)
}

func (p *heldProvider) closedSessions() []string {
	p.closeMu.Lock()
	defer p.closeMu.Unlock()
	return slices.Clone(p.closed)
}

func (p *heldProvider) prompts() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []string
	for _, turn := range p.turns {
		out = append(out, turn.Prompt)
	}
	return out
}

func startSession(t *testing.T, mgr *Manager, provider, prompt string) protocol.SessionSnapshot {
	t.Helper()
	snap, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Prompt: prompt, Config: protocol.SessionConfig{Provider: provider, Title: "Demo agent"}})
	if err != nil {
		t.Fatal(err)
	}
	return snap
}

func TestDeletedSessionStaysDeletedWhenItsTurnEnds(t *testing.T) {
	prov := newHeldProvider("alpha")
	mgr, st := newRewindTestManager(t, prov)
	snap := startSession(t, mgr, "alpha", "one")
	<-prov.started
	if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: snap.ID, Text: "two"}); err != nil {
		t.Fatal(err)
	}
	la, _ := mgr.lookup(snap.ID)
	if err := mgr.Delete(snap.ID); err != nil {
		t.Fatal(err)
	}
	close(prov.release)
	waitFor(t, "the turn to end", func() bool {
		la.mu.Lock()
		defer la.mu.Unlock()
		return la.snap.ActiveTurnID == "" && la.handover == nil
	})
	waitFor(t, "what the turn wrote to go", func() bool {
		rows, _, _, err := st.FetchTimeline(snap.ID, 0, 100, true)
		return err == nil && len(rows) == 0
	})
	if _, found, err := st.GetSession(snap.ID); err != nil || found {
		t.Fatalf("the deleted session is back in the store: found=%v err=%v", found, err)
	}
	if got := prov.prompts(); len(got) != 1 {
		t.Fatalf("the queued message of a deleted session ran: %q", got)
	}
}

func TestProviderSwitchDuringACompactionTakesEffectAfterIt(t *testing.T) {
	alpha, beta := newHeldProvider("alpha"), &recordingProvider{id: "beta"}
	mgr, _ := newRewindTestManager(t, alpha, beta)
	alpha.release <- struct{}{}
	snap := runTurns(t, mgr, "alpha", "one")
	<-alpha.started
	if _, err := mgr.Compact(protocol.SessionCompactRequest{SessionID: snap.ID}); err != nil {
		t.Fatal(err)
	}
	<-alpha.started
	switchProvider(t, mgr, snap.ID, "beta")
	alpha.release <- struct{}{}
	waitTurnFinished(t, mgr, snap.ID)
	after, _ := mgr.Get(snap.ID)
	if after.Persistence != nil || after.Labels[providerSwitchFromLabel] != "" {
		t.Fatalf("beta was left with alpha's session: persistence=%+v labels=%v", after.Persistence, after.Labels)
	}
	sendAndWait(t, mgr, snap.ID, "two")
	if turn := beta.lastTurn(); turn.Resume != nil || !strings.Contains(turn.Prompt, "[User] one") {
		t.Fatalf("beta must start with the conversation: resume=%+v prompt:\n%s", turn.Resume, turn.Prompt)
	}
}

func TestSessionArchivedDuringATurnIsClosedAfterIt(t *testing.T) {
	prov := newHeldProvider("alpha")
	mgr, _ := newRewindTestManager(t, prov)
	snap := startSession(t, mgr, "alpha", "one")
	<-prov.started
	if _, err := mgr.Archive(snap.ID, true); err != nil {
		t.Fatal(err)
	}
	if got := prov.closedSessions(); len(got) != 0 {
		t.Fatalf("closed during the turn: %v", got)
	}
	close(prov.release)
	waitFor(t, "the provider session to be closed", func() bool { return slices.Contains(prov.closedSessions(), snap.ID) })
}

func TestStopAsATurnEndsKeepsTheQueueWaiting(t *testing.T) {
	prov := newHeldProvider("alpha")
	mgr, _ := newRewindTestManager(t, prov)
	prov.ending = func(req providers.TurnRequest) { _ = mgr.Abort(req.SessionID) }
	snap := startSession(t, mgr, "alpha", "one")
	<-prov.started
	if _, err := mgr.SendMessage(protocol.SendSessionMessageRequest{SessionID: snap.ID, Text: "two"}); err != nil {
		t.Fatal(err)
	}
	close(prov.release)
	waitTurnFinished(t, mgr, snap.ID)
	after, _ := mgr.Get(snap.ID)
	if got := prov.prompts(); len(got) != 1 || len(after.QueuedMessages) != 1 {
		t.Fatalf("the stop was ignored: ran %q, queue %+v", got, after.QueuedMessages)
	}
}

// midRewindProvider runs during at the time of its native rewind.
type midRewindProvider struct {
	rewindingProvider
	during func()
}

func (p *midRewindProvider) RewindConversation(ctx context.Context, req providers.RewindRequest) (*protocol.SessionPersistenceHandle, error) {
	p.during()
	return p.rewindingProvider.RewindConversation(ctx, req)
}

func rewindTo(t *testing.T, mgr *Manager, sessionID, text string) protocol.SessionSnapshot {
	t.Helper()
	target := userRow(t, activeRows(t, mgr, sessionID), text)
	snap, err := mgr.Rewind(protocol.RewindSessionRequest{SessionID: sessionID, ToSequence: target.Sequence, Mode: "conversation"})
	if err != nil {
		t.Fatal(err)
	}
	return snap
}

func TestProviderSwitchDuringARewindKeepsTheSessionsApart(t *testing.T) {
	alpha, beta := &midRewindProvider{rewindingProvider: rewindingProvider{recordingProvider{id: "alpha"}}}, &recordingProvider{id: "beta"}
	mgr, _ := newRewindTestManager(t, alpha, beta)
	snap := runTurns(t, mgr, "alpha", "one", "two")
	alpha.during = func() { switchProvider(t, mgr, snap.ID, "beta") }
	if after := rewindTo(t, mgr, snap.ID, "two"); after.Persistence != nil {
		t.Fatalf("beta got alpha's session: %+v", after.Persistence)
	}
	sendAndWait(t, mgr, snap.ID, "three")
	if turn := beta.lastTurn(); turn.Resume != nil || !strings.Contains(turn.Prompt, "[User] one") || strings.Contains(turn.Prompt, "[User] two") {
		t.Fatalf("beta must start with what the rewind kept: resume=%+v prompt:\n%s", turn.Resume, turn.Prompt)
	}
}

func TestProviderStartsNoTurnDuringARewind(t *testing.T) {
	alpha := &midRewindProvider{rewindingProvider: rewindingProvider{recordingProvider{id: "alpha"}}}
	mgr, _ := newRewindTestManager(t, alpha)
	snap := runTurns(t, mgr, "alpha", "one", "two")
	started := false
	alpha.during = func() {
		_, _, done, ok := mgr.startAutonomousTurn(snap.ID, "turn-own")
		if started = ok; ok {
			done(providers.TurnResult{}, nil)
		}
	}
	rewindTo(t, mgr, snap.ID, "two")
	if started {
		t.Fatal("the provider's own turn ran in the conversation that was being rewound")
	}
}

// historyProvider runs reading while it reads the history of a session to resume.
type historyProvider struct {
	recordingProvider
	reading func()
	err     error
}

func (p *historyProvider) ReadSessionHistory(context.Context, string, string) ([]protocol.TimelineItem, error) {
	if p.err != nil {
		return nil, p.err
	}
	p.reading()
	return []protocol.TimelineItem{{Type: protocol.TimelineUserMessage, Text: "earlier"}}, nil
}

func TestChangesWhileTheHistoryIsReadAreKept(t *testing.T) {
	prov := &historyProvider{recordingProvider: recordingProvider{id: "alpha"}}
	mgr, st := newRewindTestManager(t, prov)
	prov.reading = func() {
		if _, err := mgr.Update(protocol.UpdateSessionRequest{SessionID: mgr.List("", true)[0].ID, Title: "Renamed"}); err != nil {
			t.Error(err)
		}
	}
	snap, err := mgr.Create(protocol.CreateSessionRequest{
		Cwd:        t.TempDir(),
		Config:     protocol.SessionConfig{Provider: "alpha", Title: "Imported"},
		ResumeFrom: &protocol.SessionPersistenceHandle{Provider: "alpha", ProviderSessionID: "session-9"},
	})
	if err != nil {
		t.Fatal(err)
	}
	saved, _, err := st.GetSession(snap.ID)
	if err != nil || snap.Title != "Renamed" || saved.Title != "Renamed" || saved.LastSequence == 0 {
		t.Fatalf("title %q, stored %q at %d, %v", snap.Title, saved.Title, saved.LastSequence, err)
	}
}

// An import of a conversation that the agent does not have used to leave an empty session, whose first message then failed.
func TestImportNeedsAConversation(t *testing.T) {
	mgr, _ := newRewindTestManager(t, &historyProvider{recordingProvider: recordingProvider{id: "alpha"}, err: providers.ErrNoSuchConversation})
	_, err := mgr.Create(protocol.CreateSessionRequest{
		Cwd:        t.TempDir(),
		Config:     protocol.SessionConfig{Provider: "alpha"},
		ResumeFrom: &protocol.SessionPersistenceHandle{Provider: "alpha", ProviderSessionID: "session-9"},
	})
	if err == nil || !strings.Contains(err.Error(), "session-9") {
		t.Errorf("import ended with %v", err)
	}
	if list := mgr.List("", true); len(list) != 0 {
		t.Errorf("it left %d sessions", len(list))
	}
}
