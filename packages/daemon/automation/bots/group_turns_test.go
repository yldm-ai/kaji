//go:build !js

package bots

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/daemon/agents/session"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// groupProvider answers each turn with what reply returns for its prompt and reports the prompt on started before that.
type groupProvider struct {
	started chan string
	reply   func(ctx context.Context, prompt string) string
	// turn takes the place of reply when it is set, for turns that ask their owner.
	turn func(ctx context.Context, req providers.TurnRequest) string
	// files gets the attachments of each turn that has some.
	files chan []protocol.SessionAttachment
}

func (p *groupProvider) ID() string { return "grouptest" }

func (p *groupProvider) Snapshot(context.Context) protocol.ProviderSnapshotEntry {
	return protocol.ProviderSnapshotEntry{Provider: "grouptest", Status: protocol.ProviderStatusReady, Enabled: true}
}

func (p *groupProvider) Capabilities() protocol.AgentCapabilityFlags {
	return protocol.AgentCapabilityFlags{}
}

func (p *groupProvider) ListProviderSessions(context.Context, string) ([]protocol.ProviderSessionSummary, error) {
	return nil, nil
}

func (p *groupProvider) RunTurn(ctx context.Context, req providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	p.started <- req.Prompt
	if len(req.Attachments) > 0 {
		p.files <- req.Attachments
	}
	reply := func() string { return p.reply(ctx, req.Prompt) }
	if p.turn != nil {
		reply = func() string { return p.turn(ctx, req) }
	}
	if text := reply(); text != "" {
		sink.OnAssistantDelta(text)
	}
	return providers.TurnResult{}, ctx.Err()
}

type groupFixture struct {
	svc      *Service
	deps     Deps
	store    *store.Store
	sessions *session.Manager
	provider *groupProvider
	messages chan protocol.BotGroupMessage
	settled  chan session.TurnSettled
	access   *accessRecord
}

// accessRecord collects what the bots enter in the access log.
type accessRecord struct {
	mu      sync.Mutex
	entries []protocol.AccessLogEntry
}

func (r *accessRecord) record(by protocol.AccessActor, e protocol.AccessLogEntry) func(error) {
	return func(err error) {
		if err != nil {
			return
		}
		r.mu.Lock()
		defer r.mu.Unlock()
		e.By = by
		r.entries = append(r.entries, e)
	}
}

// newGroupFixture runs groups on a real session manager. The replies of the bots arrive on messages, and each turn end on settled.
func newGroupFixture(t *testing.T, reply func(ctx context.Context, prompt string) string) *groupFixture {
	t.Helper()
	return newGroupFixtureAt(t, ":memory:", reply)
}

// newGroupFixtureAt is newGroupFixture with its database in home.
func newGroupFixtureAt(t *testing.T, home string, reply func(ctx context.Context, prompt string) string) *groupFixture {
	t.Helper()
	st, err := store.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	reg := providers.NewRegistry(protocol.DaemonConfig{})
	f := &groupFixture{
		store:    st,
		provider: &groupProvider{started: make(chan string, 64), reply: reply, files: make(chan []protocol.SessionAttachment, 64)},
		messages: make(chan protocol.BotGroupMessage, 64),
		settled:  make(chan session.TurnSettled, 64),
	}
	reg.Register(f.provider)
	if f.sessions, err = session.NewManager(st, reg); err != nil {
		t.Fatal(err)
	}
	f.deps = Deps{
		HomeDir:  t.TempDir(),
		Store:    st,
		Sessions: f.sessions,
		Config:   func() protocol.DaemonConfig { return protocol.DaemonConfig{DefaultProvider: "grouptest"} },
		OnGroupMessage: func(m protocol.BotGroupMessage) {
			if m.SenderType != "owner" {
				f.messages <- m
			}
		},
	}
	f.access = &accessRecord{}
	f.deps.Record = f.access.record
	f.svc = NewService(f.deps)
	f.sessions.Subscribe("group-fixture", session.Listener{OnTurnSettled: func(ev session.TurnSettled) { f.settled <- ev }})
	return f
}

func (f *groupFixture) group(t *testing.T, names ...string) (protocol.BotGroup, []protocol.Bot) {
	t.Helper()
	var ids []string
	var bots []protocol.Bot
	for _, name := range names {
		b, err := f.svc.CreateBot(protocol.BotCreateRequest{Name: name, Provider: "grouptest"})
		if err != nil {
			t.Fatal(err)
		}
		bots, ids = append(bots, b), append(ids, b.ID)
	}
	g, err := f.svc.UpsertGroup(protocol.BotGroup{Name: "Desk", MemberBotIDs: ids, RoutingMode: protocol.BotGroupRoutingAll})
	if err != nil {
		t.Fatal(err)
	}
	return g, bots
}

func (f *groupFixture) send(t *testing.T, groupID, content string) protocol.BotGroupSendResponse {
	t.Helper()
	res, err := f.svc.SendGroupMessage(t.Context(), protocol.BotGroupSendRequest{GroupID: groupID, Content: content})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func receive[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(20 * time.Second):
		t.Fatalf("no %s", what)
		panic("unreachable")
	}
}

// echoTrigger answers with the one of words that stands last in the prompt, which is the message the bot was woken for.
func echoTrigger(words ...string) func(context.Context, string) string {
	return func(_ context.Context, prompt string) string {
		best, at := "", -1
		for _, w := range words {
			if i := strings.LastIndex(prompt, w); i > at {
				best, at = w, i
			}
		}
		return "reply to " + best
	}
}

func TestGroupReplyOfASessionWithALongHistory(t *testing.T) {
	f := newGroupFixture(t, echoTrigger("first-question", "second-question"))
	g, _ := f.group(t, "Ann")
	sent := f.send(t, g.ID, "first-question")
	if m := receive(t, f.messages, "first reply"); m.Content != "reply to first-question" {
		t.Fatalf("first reply = %q", m.Content)
	}
	for range 250 {
		if _, err := f.store.AppendTimelineRow(sent.SessionIDs[0], 1, protocol.TimelineItem{Type: protocol.TimelineNotification, Text: "work"}); err != nil {
			t.Fatal(err)
		}
	}
	second := f.send(t, g.ID, "second-question")
	if m := receive(t, f.messages, "reply after a long history"); m.Content != "reply to second-question" || m.ReplyToID != second.Message.ID {
		t.Fatalf("second reply = %+v", m)
	}
}

func TestGroupTurnWithoutTextDoesNotRepeatTheLastReply(t *testing.T) {
	f := newGroupFixture(t, func(ctx context.Context, prompt string) string {
		word := strings.TrimPrefix(echoTrigger("first-question", "stay-quiet", "speak-again")(ctx, prompt), "reply to ")
		if word == "stay-quiet" {
			return ""
		}
		return "reply to " + word
	})
	g, _ := f.group(t, "Ann")
	f.send(t, g.ID, "first-question")
	receive(t, f.messages, "first reply")
	receive(t, f.settled, "first turn end")
	f.send(t, g.ID, "stay-quiet")
	receive(t, f.settled, "quiet turn end")
	if m := receive(t, f.messages, "word about the quiet turn"); m.SenderType != "system" || m.Content != "Ann (@ann) finished without a reply." {
		t.Fatalf("the group got %+v about a turn without text", m)
	}
	f.send(t, g.ID, "speak-again")
	if m := receive(t, f.messages, "next message of the bot"); m.Content != "reply to speak-again" {
		t.Fatalf("the group got %q after a turn without text", m.Content)
	}
}

func TestGroupMessageDuringAReplyKeepsBothReplies(t *testing.T) {
	gate := make(chan struct{})
	f := newGroupFixture(t, func(ctx context.Context, prompt string) string {
		<-gate
		return echoTrigger("first-question", "second-question")(ctx, prompt)
	})
	g, _ := f.group(t, "Ann")
	first := f.send(t, g.ID, "first-question")
	receive(t, f.provider.started, "first turn")
	second := f.send(t, g.ID, "second-question")
	close(gate)
	got := map[string]string{}
	for range 2 {
		m := receive(t, f.messages, "reply")
		got[m.ReplyToID] = m.Content
	}
	if got[first.Message.ID] != "reply to first-question" || got[second.Message.ID] != "reply to second-question" {
		t.Fatalf("replies = %v, want one for %s and one for %s", got, first.Message.ID, second.Message.ID)
	}
}

func TestGroupReplyOutlivesTheService(t *testing.T) {
	gate := make(chan struct{})
	f := newGroupFixture(t, func(context.Context, string) string {
		<-gate
		return "done after the restart"
	})
	g, _ := f.group(t, "Ann")
	sent := f.send(t, g.ID, "long-job")
	receive(t, f.provider.started, "turn")
	// The daemon that asked is gone; its successor hears the end of the turn.
	f.svc.unsubSessions()
	NewService(f.deps)
	close(gate)
	if m := receive(t, f.messages, "reply of a turn from before the restart"); m.Content != "done after the restart" || m.ReplyToID != sent.Message.ID || m.Hop != 1 {
		t.Fatalf("reply = %+v", m)
	}
}

func TestWakingAGroupKeepsEditsMadeMeanwhile(t *testing.T) {
	f := newGroupFixture(t, func(context.Context, string) string { return "ok" })
	g, bots := f.group(t, "Ann")
	var once sync.Once
	f.sessions.Subscribe("edit", session.Listener{OnSessionUpdate: func(a protocol.SessionSnapshot) {
		if a.Labels["kaji.bot_role"] == "group" {
			once.Do(func() {
				edited := g
				edited.Name = "Renamed"
				if _, err := f.svc.UpsertGroup(edited); err != nil {
					t.Error(err)
				}
			})
		}
	}})
	sent := f.send(t, g.ID, "hello")
	got, _, err := f.store.GetBotGroup(g.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "Renamed" || got.MemberSessions[bots[0].ID] != sent.SessionIDs[0] {
		t.Fatalf("group after a rename during the wake = %q with sessions %v, want Renamed with %v", got.Name, got.MemberSessions, sent.SessionIDs)
	}
}

func TestWakingADeletedGroupDoesNotBringItBack(t *testing.T) {
	f := newGroupFixture(t, func(context.Context, string) string { return "ok" })
	g, _ := f.group(t, "Ann")
	var once sync.Once
	var sessionID string
	f.sessions.Subscribe("delete", session.Listener{OnSessionUpdate: func(a protocol.SessionSnapshot) {
		if a.Labels["kaji.bot_role"] == "group" {
			once.Do(func() {
				sessionID = a.ID
				if err := f.svc.DeleteGroup(g.ID); err != nil {
					t.Error(err)
				}
			})
		}
	}})
	// Whether the message is reported as sent is not the point: the group must stay deleted.
	_, _ = f.svc.SendGroupMessage(t.Context(), protocol.BotGroupSendRequest{GroupID: g.ID, Content: "hello"})
	if _, ok, err := f.store.GetBotGroup(g.ID); ok || err != nil {
		t.Fatalf("the deleted group is back: %v, err=%v", ok, err)
	}
	if snap, ok := f.sessions.Get(sessionID); !ok || !snap.Archived {
		t.Fatalf("the session of a deleted group stays open: %+v", snap)
	}
}

func TestConcurrentGroupMessagesKeepEverySession(t *testing.T) {
	f := newGroupFixture(t, func(context.Context, string) string { return "ok" })
	names := []string{"Ann", "Bob", "Cid", "Dee", "Eve", "Fay", "Gus", "Hal"}
	g, _ := f.group(t, names...)
	var wg sync.WaitGroup
	for _, name := range append(names, names...) {
		wg.Go(func() {
			if _, err := f.svc.SendGroupMessage(context.Background(), protocol.BotGroupSendRequest{GroupID: g.ID, Content: fmt.Sprintf("@%s hello", strings.ToLower(name))}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	got, _, err := f.store.GetBotGroup(g.ID)
	if err != nil {
		t.Fatal(err)
	}
	open := 0
	for _, a := range f.sessions.List("", false) {
		if a.Labels["kaji.bot_role"] == "group" {
			open++
		}
	}
	if len(got.MemberSessions) != len(names) || open != len(names) {
		t.Fatalf("%d sessions recorded and %d started for %d bots", len(got.MemberSessions), open, len(names))
	}
}

func TestRemovingAGroupMemberArchivesItsSession(t *testing.T) {
	f := newGroupFixture(t, func(context.Context, string) string { return "ok" })
	g, bots := f.group(t, "Ann", "Bob")
	f.send(t, g.ID, "hello")
	receive(t, f.messages, "reply")
	receive(t, f.messages, "reply")
	// The app sends back the whole group it shows, sessions included.
	shown, _, err := f.store.GetBotGroup(g.ID)
	if err != nil || len(shown.MemberSessions) != 2 {
		t.Fatalf("sessions = %v, err=%v", shown.MemberSessions, err)
	}
	left := shown.MemberSessions[bots[1].ID]
	shown.MemberBotIDs = []string{bots[0].ID}
	saved, err := f.svc.UpsertGroup(shown)
	if err != nil {
		t.Fatal(err)
	}
	if len(saved.MemberSessions) != 1 || saved.MemberSessions[bots[0].ID] == "" {
		t.Fatalf("sessions after Bob left = %v", saved.MemberSessions)
	}
	if snap, ok := f.sessions.Get(left); !ok || !snap.Archived {
		t.Fatalf("Bob's session stays open: %+v", snap)
	}
}

func TestConcurrentGroupMemoryNotesAreAllKept(t *testing.T) {
	f := newGroupFixture(t, func(context.Context, string) string { return "" })
	g, _ := f.group(t, "Ann")
	appendNote := func(note string) (protocol.BotGroupMemorySnapshot, error) {
		return f.svc.SetGroupMemory(protocol.BotGroupMemoryUpdateRequest{GroupID: g.ID, Content: note, Mode: "append"})
	}
	var wg sync.WaitGroup
	for i := range 24 {
		wg.Go(func() {
			if _, err := appendNote(fmt.Sprintf("fact number %02d", i)); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	snap, err := f.svc.GetGroupMemory(g.ID)
	if err != nil {
		t.Fatal(err)
	}
	for i := range 24 {
		if want := fmt.Sprintf("fact number %02d", i); !strings.Contains(snap.SharedMemory, want) {
			t.Errorf("lost %q", want)
		}
	}
	// A note that is part of a longer one says something else.
	if _, err := appendNote("Never deploy on Friday"); err != nil {
		t.Fatal(err)
	}
	snap, err = appendNote("deploy on Friday")
	if err != nil || strings.Count(snap.SharedMemory, "deploy on Friday") != 2 {
		t.Fatalf("the shorter note was dropped: %q, err=%v", snap.SharedMemory, err)
	}
	if again, err := appendNote("deploy on Friday"); err != nil || again.SharedMemory != snap.SharedMemory {
		t.Fatalf("a repeated note was added again: %q, err=%v", again.SharedMemory, err)
	}
}

// A turn that the session compacts itself after is reported twice: when it ends, and once more when the compaction was the last of the work.
func TestGroupTurnReportedTwiceIsAnsweredOnce(t *testing.T) {
	for _, tc := range []struct {
		name          string
		byTool, quiet bool
		failed        bool // the second report says that the work failed
		want          string
	}{
		{name: "posted", want: "reply to first-question"},
		{name: "posted by the bot itself", byTool: true, want: "posted by the tool"},
		{name: "posted before the failure", failed: true, want: "reply to first-question"},
		{name: "silent until the failure", quiet: true, failed: true, want: "failed to reply: compacting failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var f *groupFixture
			var g protocol.BotGroup
			var bots []protocol.Bot
			f = newGroupFixture(t, func(ctx context.Context, prompt string) string {
				reply := echoTrigger("first-question", "second-question")(ctx, prompt)
				if reply != "reply to first-question" {
					return reply
				}
				if tc.byTool {
					if _, err := f.svc.SendGroupMessage(ctx, protocol.BotGroupSendRequest{GroupID: g.ID, SenderType: "bot", SenderID: bots[0].ID, Content: "posted by the tool"}); err != nil {
						t.Error(err)
					}
				}
				if tc.quiet {
					return ""
				}
				return reply
			})
			g, bots = f.group(t, "Ann")
			// The test passes the turn ends on by itself.
			f.svc.unsubSessions()

			f.send(t, g.ID, "first-question")
			end := receive(t, f.settled, "first turn end")
			end.Continues = true
			f.svc.handleGroupTurnSettled(end)
			end.Continues, end.Failed = false, tc.failed
			if tc.failed {
				end.Session.LastError = "compacting failed"
			}
			f.svc.handleGroupTurnSettled(end)
			if m := receive(t, f.messages, "answer to the first question"); !strings.HasSuffix(m.Content, tc.want) {
				t.Fatalf("the group got %q, want %q", m.Content, tc.want)
			}

			f.send(t, g.ID, "second-question")
			f.svc.handleGroupTurnSettled(receive(t, f.settled, "second turn end"))
			if m := receive(t, f.messages, "answer to the second question"); m.Content != "reply to second-question" {
				t.Fatalf("the group got %q after the first question was answered", m.Content)
			}
			f.svc.groupMu.Lock()
			defer f.svc.groupMu.Unlock()
			if len(f.svc.groupTurns) != 0 {
				t.Fatalf("turns still expected: %v", f.svc.groupTurns)
			}
		})
	}
}

func TestGroupTurnThatFollowsAnotherIsAnsweredToo(t *testing.T) {
	f := newGroupFixture(t, echoTrigger("first-question"))
	g, _ := f.group(t, "Ann")
	f.svc.unsubSessions()
	sent := f.send(t, g.ID, "first-question")
	end := receive(t, f.settled, "turn end")
	end.Continues = true
	f.svc.handleGroupTurnSettled(end)
	receive(t, f.messages, "first reply")
	if _, err := f.store.AppendTimelineRow(end.Session.ID, 1, protocol.TimelineItem{TurnID: "goal-turn", Type: protocol.TimelineAssistantMessage, Text: "the goal is reached"}); err != nil {
		t.Fatal(err)
	}
	end.TurnID, end.Continues = "goal-turn", false
	f.svc.handleGroupTurnSettled(end)
	if m := receive(t, f.messages, "reply of the goal's turn"); m.Content != "the goal is reached" || m.ReplyToID != sent.Message.ID {
		t.Fatalf("reply = %+v", m)
	}
}

func TestSilentPartsStayOutOfTheGroup(t *testing.T) {
	f := newGroupFixture(t, func(ctx context.Context, prompt string) string {
		if echoTrigger("first-question", "second-question")(ctx, prompt) == "reply to first-question" {
			return "[PASS][PASS][PASS]"
		}
		return "[PASS]The build is green.[PASS]"
	})
	g, _ := f.group(t, "Ann")
	f.send(t, g.ID, "first-question")
	receive(t, f.settled, "end of the silent turn")
	if m := receive(t, f.messages, "word about the silent turn"); m.SenderType != "system" {
		t.Fatalf("the group got %+v about a silent turn", m)
	}
	f.send(t, g.ID, "second-question")
	if m := receive(t, f.messages, "answer to the second question"); m.Content != "The build is green." {
		t.Fatalf("the group got %q", m.Content)
	}
}

// helperGroup is a group whose bot gives "build it" to a session of its own, which ends when the returned function is called.
func helperGroup(t *testing.T, first string) (f *groupFixture, g protocol.BotGroup, finish func()) {
	t.Helper()
	release := make(chan struct{})
	f = newGroupFixture(t, nil)
	f.provider.turn = func(ctx context.Context, req providers.TurnRequest) string {
		switch {
		case req.Prompt == "helper work":
			select {
			case <-release:
			case <-ctx.Done():
			}
			return "built"
		case strings.Contains(req.Prompt, "still there?"):
			return "Yes."
		case strings.Contains(req.Prompt, "build it"):
			if _, err := f.sessions.Create(protocol.CreateSessionRequest{Prompt: "helper work", Cwd: t.TempDir(), CallerSessionID: req.SessionID, NotifyOnFinish: true, Config: protocol.SessionConfig{Provider: "grouptest"}}); err != nil {
				t.Error(err)
			}
			return first
		}
		return "The helper is done."
	}
	g, _ = f.group(t, "Ann")
	return f, g, sync.OnceFunc(func() { close(release) })
}

func TestGroupHearsWhatAHelperOfItsBotBrought(t *testing.T) {
	for _, first := range []string{"", "I gave it to a helper."} {
		f, g, finish := helperGroup(t, first)
		asked := f.send(t, g.ID, "build it").Message
		if end := receive(t, f.settled, "end of the first turn"); end.Session.WaitingOn == nil {
			t.Fatal("the bot does not wait for its helper")
		}
		if first != "" {
			if m := receive(t, f.messages, "first reply"); m.Content != first {
				t.Fatalf("the group got %+v first", m)
			}
		}
		finish()
		if m := receive(t, f.messages, "reply after the helper"); m.Content != "The helper is done." || m.ReplyToID != asked.ID {
			t.Fatalf("after %q the group got %+v", first, m)
		}
	}
}

// A stop also ends what a bot only waits for. Nothing of it reaches the group, also not once the group goes on.
func TestStoppingAGroupStopsAHelper(t *testing.T) {
	f, g, _ := helperGroup(t, "I gave it to a helper.")
	f.send(t, g.ID, "build it")
	receive(t, f.messages, "first reply")
	receive(t, f.settled, "end of the first turn")
	if stopped, err := f.svc.StopGroup(g.ID); err != nil || stopped != 1 {
		t.Fatalf("the stop reached %d bots, %v", stopped, err)
	}
	if m := receive(t, f.messages, "note of the stop"); m.SenderType != "system" {
		t.Fatalf("the group got %+v at the stop", m)
	}
	// Nobody else ends the helper.
	receive(t, f.settled, "end of the helper")
	if stopped, err := f.svc.StopGroup(g.ID); err != nil || stopped != 0 {
		t.Fatalf("a second stop reached %d bots, %v", stopped, err)
	}
	f.send(t, g.ID, "still there?")
	if m := receive(t, f.messages, "reply after the stop"); m.Content != "Yes." {
		t.Fatalf("a stopped group got %+v", m)
	}
}

// The end of a reply reads whether the group was stopped just before it wakes the bot it names, and the stop can come in between.
func TestAStopVoidsAWakeOnItsWay(t *testing.T) {
	f := newGroupFixture(t, func(context.Context, string) string { return "Yes." })
	g, bots := f.group(t, "Ann", "Ben")
	before := f.svc.currentGroupRunGen(g.ID)
	if _, err := f.svc.StopGroup(g.ID); err != nil {
		t.Fatal(err)
	}
	msg := protocol.BotGroupMessage{ID: "gmsg-late", GroupID: g.ID, SenderType: "bot", SenderID: bots[0].ID, Content: "@ben your turn"}
	if _, sessions := f.svc.wakeGroupBots(g, bots, msg, bots[1:], 2, before, false, ""); len(sessions) > 0 {
		t.Fatal("a bot woke after the group was stopped")
	}
	if _, sessions := f.svc.wakeGroupBots(g, bots, msg, bots[1:], 2, f.svc.currentGroupRunGen(g.ID), false, ""); len(sessions) != 1 {
		t.Fatal("a wake that nobody stopped did not arrive")
	}
}

func TestAStoppedBotWakesNobodyWithItsTool(t *testing.T) {
	f := newGroupFixture(t, nil)
	var g protocol.BotGroup
	late := make(chan error, 1)
	f.provider.turn = func(ctx context.Context, req providers.TurnRequest) string {
		if !strings.Contains(req.Prompt, "@ann begin") {
			t.Error("another bot woke")
			return "Yes."
		}
		<-ctx.Done()
		// The provider ends, but the call of its tool was on its way.
		for !f.sessions.Stopped(req.SessionID) {
			time.Sleep(time.Millisecond)
		}
		_, err := f.svc.SendGroupMessage(context.Background(), protocol.BotGroupSendRequest{GroupID: g.ID, SenderType: "bot", SenderID: g.MemberBotIDs[0], Content: "@ben your turn", CallerSessionID: req.SessionID})
		late <- err
		return ""
	}
	g, _ = f.group(t, "Ann", "Ben")
	f.send(t, g.ID, "@ann begin")
	receive(t, f.provider.started, "turn")
	if stopped, err := f.svc.StopGroup(g.ID); err != nil || stopped != 1 {
		t.Fatalf("the stop reached %d bots, %v", stopped, err)
	}
	if err := receive(t, late, "answer to the late call"); err == nil {
		t.Fatal("a stopped bot could still post")
	}
	receive(t, f.settled, "end of the turn")
}

// What a bot said before its turn failed is shown as that: the group hears of the failure, and no other bot takes it for an answer.
func TestGroupTurnThatFailsHalfwayIsNoAnswer(t *testing.T) {
	f := newGroupFixture(t, func(_ context.Context, prompt string) string {
		if strings.Contains(prompt, "first-question") {
			return "I look at it and then @bob can deploy"
		}
		return "deployed"
	})
	g, _ := f.group(t, "Ann", "Bob")
	f.svc.unsubSessions()
	f.send(t, g.ID, "@ann first-question")
	end := receive(t, f.settled, "turn end")
	end.Failed, end.Session.LastError = true, "the connection broke"
	f.svc.handleGroupTurnSettled(end)
	if m := receive(t, f.messages, "what it said"); !strings.HasPrefix(m.Content, "I look at it") {
		t.Fatalf("the group got %+v", m)
	}
	if m := receive(t, f.messages, "the failure"); !m.IsError || !strings.Contains(m.Content, "(@ann)") || !strings.HasSuffix(m.Content, "the connection broke") {
		t.Fatalf("the group got %+v", m)
	}
	f.svc.groupMu.Lock()
	defer f.svc.groupMu.Unlock()
	if len(f.svc.groupTurns) != 0 {
		t.Fatalf("another bot was woken: %v", f.svc.groupTurns)
	}
}
