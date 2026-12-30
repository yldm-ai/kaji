package state

import (
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestSlotCardsOrderAndScope(t *testing.T) {
	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	sessions := []protocol.SessionSnapshot{
		{ID: "parent", WorkspaceID: "ws", PendingQuestions: []protocol.SessionQuestionRequest{{ID: "q1", CreatedAt: t0}}},
		{ID: "child", WorkspaceID: "ws", PendingPermissions: []protocol.SessionPermissionRequest{{ID: "p2", CreatedAt: t0.Add(2 * time.Second)}}},
		{ID: "side", WorkspaceID: "ws", PendingPermissions: []protocol.SessionPermissionRequest{{ID: "p1", CreatedAt: t0.Add(time.Second)}}},
		{ID: "elsewhere", WorkspaceID: "other", PendingPermissions: []protocol.SessionPermissionRequest{{ID: "p3", CreatedAt: t0}}},
		{ID: "archived", WorkspaceID: "ws", Archived: true, PendingPermissions: []protocol.SessionPermissionRequest{{ID: "p4", CreatedAt: t0}}},
		// A child the parent placed in another workspace, and that child's own child, still wait on the parent's workspace.
		{ID: "delegate", WorkspaceID: "other", ParentSessionID: "parent", PendingPermissions: []protocol.SessionPermissionRequest{{ID: "p5", CreatedAt: t0.Add(3 * time.Second)}}},
		{ID: "grandchild", WorkspaceID: "third", ParentSessionID: "delegate", PendingPermissions: []protocol.SessionPermissionRequest{{ID: "p6", CreatedAt: t0.Add(4 * time.Second)}}},
	}
	failure := &GitFailure{Kind: GitRecoveryCommit, WorkspaceID: "ws"}
	got := slotCards("ws", "parent", sessions, failure, "")
	want := []string{"permission:p1", "permission:p2", "permission:p5", "permission:p6", "question:q1", "git:commit:"}
	if len(got) != len(want) {
		t.Fatalf("cards %+v, want %v", got, want)
	}
	for i, k := range want {
		if got[i].Key != k {
			t.Fatalf("card %d = %q, want %q (all %+v)", i, got[i].Key, k, got)
		}
	}
	if got[1].Session.ID != "child" {
		t.Fatalf("a child's permission names the child, got %q", got[1].Session.ID)
	}
	if cards := slotCards("", "", sessions, failure, ""); len(cards) != 0 {
		t.Fatalf("no workspace shows no cards, got %+v", cards)
	}
}

// testSlot is an attention slot over fixed cards, with no daemon to answer them.
func testSlot(cards []SlotCard) *AttentionSlotState {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	app := &AppState{
		Scope:             cx,
		Toasts:            ui.NewToaster(cx),
		SelectedSessionID: core.NewSignal(cx, "a"),
		ComposerDraft:     core.NewSignal(cx, ""),
		QuestionAnswers:   core.NewSignalFunc(cx, map[string]QuestionAnswer(nil), nil),
		QuestionDrafts:    core.NewSignalFunc(cx, questionDraftMap(nil), nil),
		Sessions:          core.NewSignalFunc(cx, []protocol.SessionSnapshot(nil), nil),
		ServerInfo:        core.NewSignal(cx, protocol.ServerInfoPayload{}),
		RemoteSessions:    core.NewSignalFunc(cx, map[string]RemoteHost(nil), nil),
	}
	sl := &AttentionSlotState{app: app, current: core.NewSignal(cx, ""), AtHand: core.NewSignal(cx, false), held: core.NewSignal(cx, ""), Next: core.NewSignal(cx, ""), Open: core.NewSignal(cx, false), aside: core.NewSignalFunc[map[string]bool](cx, nil, nil)}
	sl.Cards = core.NewMemoFunc(cx, func() []SlotCard { return cards }, nil)
	sl.reason = app.NewDraftReason(cx, func() (SlotCard, bool) {
		c, _, ok := sl.Current()
		return c, ok
	})
	return sl
}

func TestAttentionSlotStepWraps(t *testing.T) {
	sl := testSlot([]SlotCard{{Key: "a"}, {Key: "b"}, {Key: "c"}})
	if c, i, ok := sl.Current(); !ok || i != 0 || c.Key != "a" {
		t.Fatalf("the first card shows first, got %q at %d", c.Key, i)
	}
	sl.Step(-1)
	if c, _, _ := sl.Current(); c.Key != "c" {
		t.Fatalf("stepping back from the first card wraps to the last, got %q", c.Key)
	}
	sl.Step(1)
	sl.Step(1)
	if c, _, _ := sl.Current(); c.Key != "b" {
		t.Fatalf("got %q, want b", c.Key)
	}
	if testSlot([]SlotCard{{Key: "a"}}).Step(1) {
		t.Fatal("one card has nothing to step to")
	}
}

// A permission that arrives goes before a question, except for one that the user is about to answer, so an answer never goes to a card that took its place.
func TestAttentionSlotKeepsTheCardAtHand(t *testing.T) {
	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	s := testSlot(nil).app
	s.SelectedWorkspaceID, s.ActiveHostID = core.NewSignal(s.Scope, "ws"), core.NewSignal(s.Scope, "local")
	s.Workspaces = core.NewSignalFunc(s.Scope, []protocol.Workspace(nil), nil)
	s.Compaction = &CompactionState{HandoffOffer: core.NewSignal(s.Scope, "")}
	s.SinglePane, s.SplitPane, s.SplitSessionID = core.NewSignal(s.Scope, false), core.NewSignal(s.Scope, PaneKind("")), core.NewSignal(s.Scope, "")
	sl := newAttentionSlotState(s.Scope, s)
	question := protocol.SessionQuestionRequest{ID: "q", CreatedAt: t0, Questions: []protocol.SessionQuestionItem{{Header: "Database", Options: []protocol.SessionQuestionOption{{Label: "SQLite"}, {Label: "PostgreSQL"}}}}}
	asked := []protocol.SessionQuestionRequest{question}
	permission := func(id string, after time.Duration) protocol.SessionPermissionRequest {
		return protocol.SessionPermissionRequest{ID: id, CreatedAt: t0.Add(after)}
	}
	sequence := int64(0)
	wait := func(questions []protocol.SessionQuestionRequest, permissions ...protocol.SessionPermissionRequest) {
		sequence++
		s.Sessions.Set([]protocol.SessionSnapshot{{ID: "a", WorkspaceID: "ws", Sequence: sequence, PendingQuestions: questions, PendingPermissions: permissions}})
	}
	shows := func(want string) {
		t.Helper()
		if c, _, _ := sl.Current(); c.Key != want {
			t.Errorf("shows %q, want %q", c.Key, want)
		}
	}
	wait(asked)
	wait(asked, permission("p1", time.Second))
	shows("permission:p1")

	// The pointer is over the question.
	wait(asked)
	sl.AtHand.Set(true)
	wait(asked, permission("p1", time.Second))
	shows("question:q")
	wait(nil, permission("p1", time.Second))
	shows("permission:p1")
	wait(nil, permission("p0", -time.Second), permission("p1", time.Second))
	shows("permission:p1")
	sl.AtHand.Set(false)
	shows("permission:p0")

	// The answer is begun, also while the user looks something up elsewhere.
	wait(asked)
	s.PickQuestionOption(question, 0, "PostgreSQL")
	wait(asked, permission("p1", time.Second))
	shows("question:q")
	sl.Step(1)
	shows("permission:p1")
}

// The split can show a session of another workspace, about which the daemon sends no notice while it is on screen, so its waits show in the slot as long as it is there.
func TestAttentionSlotCoversTheSplit(t *testing.T) {
	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	s := testSlot(nil).app
	s.SelectedWorkspaceID, s.ActiveHostID = core.NewSignal(s.Scope, "ws"), core.NewSignal(s.Scope, "local")
	s.Workspaces = core.NewSignalFunc(s.Scope, []protocol.Workspace(nil), nil)
	s.Compaction = &CompactionState{HandoffOffer: core.NewSignal(s.Scope, "")}
	s.SinglePane, s.SplitPane, s.SplitSessionID = core.NewSignal(s.Scope, false), core.NewSignal(s.Scope, PaneKind("")), core.NewSignal(s.Scope, "")
	sl := newAttentionSlotState(s.Scope, s)
	permission := func(id string, after time.Duration) []protocol.SessionPermissionRequest {
		return []protocol.SessionPermissionRequest{{ID: id, CreatedAt: t0.Add(after)}}
	}
	s.Sessions.Set([]protocol.SessionSnapshot{
		{ID: "a", WorkspaceID: "ws", PendingPermissions: permission("main", 3*time.Second)},
		{ID: "grandchild", WorkspaceID: "third", ParentSessionID: "child", PendingPermissions: permission("grandchild", 2*time.Second)},
		{ID: "beside", WorkspaceID: "other", PendingPermissions: permission("split", 0)},
		{ID: "child", WorkspaceID: "other", ParentSessionID: "beside", PendingPermissions: permission("child", time.Second)},
		{ID: "unseen", WorkspaceID: "other", PendingPermissions: permission("unseen", 0)},
	})
	waits := func(when string, want ...string) {
		t.Helper()
		var got []string
		for _, c := range sl.Cards.Get() {
			got = append(got, c.Permission.ID)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: %v wait, want %v", when, got, want)
		}
	}
	waits("without a split", "main")
	s.SplitPane.Set(PaneSessionChat)
	s.SplitSessionID.Set("beside")
	waits("beside a session of another workspace", "split", "child", "grandchild", "main")
	s.SplitSessionID.Set("a")
	waits("beside a session of the same workspace", "main")
	s.SplitSessionID.Set("beside")
	s.SplitPane.Set(PaneDiff)
	waits("once the split shows something else", "main")
}

func TestAttentionSlotDenyWithReasonOnlyForPermissions(t *testing.T) {
	q := testSlot([]SlotCard{{Key: "question:q", Kind: SlotQuestion}})
	if q.DenyWithReason("not now") || q.DeniesOnSend() {
		t.Fatal("a question card leaves the composer's text a prompt")
	}
	p := testSlot([]SlotCard{{Key: "permission:p", Kind: SlotPermission, Session: protocol.SessionSnapshot{ID: "a"}, Permission: protocol.SessionPermissionRequest{ID: "p"}}})
	p.app.Sessions.Set([]protocol.SessionSnapshot{{ID: "a", PendingPermissions: []protocol.SessionPermissionRequest{{ID: "p"}}}})
	p.app.SelectedSessionID.Set("other")
	if p.DeniesOnSend() || p.DenyWithReason("message to other") {
		t.Fatal("another session intercepted the composer")
	}
	p.app.SelectedSessionID.Set("a")
	if !p.DeniesOnSend() {
		t.Fatal("a permission card denies on send")
	}
	for _, text := range []string{"", "   ", "/compact"} {
		if p.DenyWithReason(text) {
			t.Fatalf("%q must not deny", text)
		}
	}
	p.reason.since = time.Time{}
	p.app.beginDraft()
	p.app.ComposerDraft.Set("not on this branch")
	if !p.DenyWithReason("not on this branch") {
		t.Fatal("a reason denies the permission")
	}
	if got := p.app.ComposerDraft.GetUntracked(); got != "not on this branch" {
		t.Fatalf("offline decision lost the reason: %q", got)
	}
}

// A question that was put aside answers no key before it shows again, and the ones beside it stay as they are.
func TestAQuestionPutAsideTakesNoAnswerUnseen(t *testing.T) {
	q := protocol.SessionQuestionRequest{ID: "q", Kind: "question", Questions: []protocol.SessionQuestionItem{{Header: "Database", Options: []protocol.SessionQuestionOption{{Label: "SQLite"}, {Label: "PostgreSQL"}}}}}
	sl := testSlot([]SlotCard{{Key: "question:q", Kind: SlotQuestion, Session: protocol.SessionSnapshot{ID: "a"}, Question: q}, {Key: "question:r", Kind: SlotQuestion}})
	sl.app.Sessions.Set([]protocol.SessionSnapshot{{ID: "a", PendingQuestions: []protocol.SessionQuestionRequest{q}}})
	aside := func(key string) bool { return core.Untracked(sl.app.Scope, func() bool { return sl.Aside(key) }) }
	offers := func() bool {
		return core.Untracked(sl.app.Scope, func() bool { return sl.Offers("attention.deny") || sl.Offers("attention.option.1") })
	}
	if !offers() {
		t.Fatal("a question on show can be declined")
	}
	for name, key := range map[string]func() bool{"a digit": func() bool { return sl.Option(1) }, "decline": sl.Deny, "approve": func() bool { return sl.Approve(false) }} {
		sl.PutAside("question:r", true)
		sl.PutAside("question:q", true)
		if !aside("question:q") || offers() {
			t.Fatalf("%s: the question is not put aside", name)
		}
		if !key() || aside("question:q") || !aside("question:r") {
			t.Errorf("%s does not show the question again, and only that one", name)
		}
		if a := core.Untracked(sl.app.Scope, func() QuestionAnswer { return sl.app.QuestionAnswerOf(q) }); len(a.Picked) != 0 {
			t.Errorf("%s picked %v unseen", name, a.Picked)
		}
	}
}

func TestPickQuestionDigitAdvancesThroughSingleChoices(t *testing.T) {
	sl := testSlot(nil)
	app := sl.app
	q := protocol.SessionQuestionRequest{ID: "q", Kind: "question", Questions: []protocol.SessionQuestionItem{
		{Header: "Database", Options: []protocol.SessionQuestionOption{{Label: "SQLite"}, {Label: "PostgreSQL"}}},
		{Header: "Extras", MultiSelect: true, Options: []protocol.SessionQuestionOption{{Label: "Cache"}, {Label: "Search"}}},
	}}
	if a := app.QuestionAnswerOf(q); len(a.Picked) != 0 {
		t.Fatalf("something is picked before the user picks: %+v", a.Picked)
	}
	if app.PickQuestionDigit(q, 3) {
		t.Fatal("3 names no option of the first question")
	}
	if !app.PickQuestionDigit(q, 2) {
		t.Fatal("2 names the second option")
	}
	a := app.QuestionAnswerOf(q)
	if a.Picked["Database"] != "PostgreSQL" || a.Active != 1 {
		t.Fatalf("2 picks PostgreSQL and moves on, got %+v", a)
	}
	app.PickQuestionDigit(q, 1)
	app.PickQuestionDigit(q, 2)
	if got := app.QuestionAnswerOf(q).Picked["Extras"]; got != "Cache, Search" {
		t.Fatalf("a multiple choice toggles its picks, got %q", got)
	}
	if app.PickQuestionDigit(protocol.SessionQuestionRequest{ID: "plan", Kind: QuestionKindPlan}, 1) {
		t.Fatal("a plan has no options")
	}
}

// A new session at the front of the list moves the others. A session that this one started in another workspace still shows here what it asks for after that.
func TestAttentionSlotFollowsMovedSessions(t *testing.T) {
	var s *AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1/ws", SkipFirstRun: true})
		return core.View{}
	})
	child := protocol.SessionSnapshot{ID: "child", WorkspaceID: "branch", ParentSessionID: "lead", Sequence: 1}
	s.Sessions.Set([]protocol.SessionSnapshot{{ID: "lead", WorkspaceID: "ws", Sequence: 1}, child})
	s.SelectedWorkspaceID.Set("ws")
	s.SelectedSessionID.Set("lead")
	app.Settle()
	if cards := s.Slot.Cards.Get(); len(cards) != 0 {
		t.Fatalf("nothing waits yet, got %+v", cards)
	}
	s.upsertSession(protocol.SessionSnapshot{ID: "new", WorkspaceID: "other", Sequence: 1})
	app.Settle()
	child.Sequence, child.PendingPermissions = 2, []protocol.SessionPermissionRequest{{ID: "p"}}
	s.upsertSession(child)
	app.Settle()
	if cards := s.Slot.Cards.Get(); len(cards) != 1 || cards[0].Permission.ID != "p" {
		t.Fatalf("the request of the child is not shown: %+v", cards)
	}
}
