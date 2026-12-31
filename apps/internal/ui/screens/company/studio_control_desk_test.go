//go:build !js

package company

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fakehost"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// startControlDesk is the desk of a company of four: Ken and Mia lead a mission each, whose sessions have not started, and Ada and Leo have nothing to do. The host refuses requests of type refused.
func startControlDesk(t *testing.T, refused string) (*fakehost.App, *ControlDesk) {
	t.Helper()
	now := time.Now()
	var staff []protocol.StudioEmployee
	var bots []protocol.Bot
	for i, id := range []string{"ken", "mia", "ada", "leo"} {
		staff = append(staff, protocol.StudioEmployee{ID: id, Name: id, Room: []string{"engineering", "design", "product", "ops"}[i]})
		bots = append(bots, protocol.Bot{ID: id, Name: id, Provider: "codex"})
	}
	mission := func(id, lead, room string) protocol.BotItem {
		return protocol.BotItem{ID: id, BotID: lead, WorkspaceID: "w", Title: id, Status: protocol.BotItemInProgress, CreatedAt: now, UpdatedAt: now, Studio: &protocol.StudioMission{Phase: "building", Lead: lead, Room: room}}
	}
	var d *ControlDesk
	var game *state.StudioState
	r := fakehost.Start(t, func(h *fakehost.Host) {
		h.Always(protocol.MsgBotListReq, map[string]any{"bots": bots})
		h.Always(protocol.MsgBotItemListReq, map[string]any{"items": []protocol.BotItem{mission("m1", "ken", "engineering"), mission("m2", "mia", "design")}})
		h.Always(protocol.MsgStudioStaffReq, staff)
		h.Always(protocol.MsgStudioControlReq, mission("m1", "ken", "engineering"))
		if refused != "" {
			h.Answer(refused, func(json.RawMessage) (any, string) { return nil, "the company is closed" })
		}
	}, func(cx *core.Scope, s *state.AppState) core.Node {
		game = state.NewStudio(cx, s)
		d = NewControlDesk(cx, ControlRoomDeps{
			App: s, Game: game, Items: game.Items, Bots: s.Bots.Bots.Get, Kind: func() string { return "" }, RoomName: func(room string, _ int) string { return room },
			Floors: func() int { return 1 }, FloorIndex: core.NewSignal(cx, 0), House: core.NewPersisted(cx, "test.floors", OfficeFloors{}, core.PersistOptions{}),
			Find: func(id string) protocol.BotItem {
				items := core.Untracked(cx, game.Items)
				if i := slices.IndexFunc(items, func(it protocol.BotItem) bool { return it.ID == id }); i >= 0 {
					return items[i]
				}
				return protocol.BotItem{}
			},
			ProjectID: func() string { return "" }, SeatCount: func() int { return 4 },
			SelectedID: core.NewSignal(cx, ""), FocusRoom: core.NewSignal(cx, ""), FocusSeat: core.NewSignal(cx, -1),
			EmitBeam:       func(string, string, int, string) {},
			DefaultStarter: func(string, int) protocol.BotCreateRequest { return protocol.BotCreateRequest{} },
		})
		return core.Dynamic(func(cx *core.Scope) core.Node {
			for _, e := range d.Roster() {
				if e.ID == d.Deps.SelectedID.Get() && len(e.Permissions) > 0 {
					return d.Permission(cx, e)
				}
				if e.ID == d.Deps.SelectedID.Get() && len(e.Questions) > 0 {
					return d.Question(cx, e)
				}
				if e.ID == d.Deps.SelectedID.Get() {
					return d.Reassign(cx, e)
				}
			}
			return core.View{}
		})
	}, nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))
	r.WaitUntil(10*time.Second, func() bool {
		return game.Ready.GetUntracked() && game.StaffRead.GetUntracked() && len(r.State.Bots.Bots.GetUntracked()) == len(bots)
	})
	r.Settle()
	return r, d
}

func (d *ControlDesk) employee(t *testing.T, id string) ControlEmployee {
	t.Helper()
	for _, e := range d.Roster() {
		if e.EmployeeID == id {
			return e
		}
	}
	t.Fatalf("%s is not on the roster", id)
	return ControlEmployee{}
}

// TestBroadcastReachesEveryMission sends one text to two missions at once.
func TestBroadcastReachesEveryMission(t *testing.T) {
	r, d := startControlDesk(t, "")
	var replies []bool
	d.BroadcastEnded = func(text string, ok bool) { replies = append(replies, text == "Ship on Friday" && ok) }
	d.BroadcastText.Set("Ship on Friday")
	d.SendBroadcast(false)
	r.WaitUntil(5*time.Second, func() bool { return len(r.Host.Got(protocol.MsgStudioControlReq)) == 2 })
	r.WaitUntil(5*time.Second, func() bool { return len(replies) != 0 })
	if !slices.Equal(replies, []bool{true}) {
		t.Fatalf("delivery reports = %v", replies)
	}
	r.WaitFor("text:Broadcast sent", 5*time.Second)
	seen := map[string]bool{}
	for _, raw := range r.Host.Got(protocol.MsgStudioControlReq) {
		var req protocol.StudioControl
		if err := json.Unmarshal(raw, &req); err != nil || req.Assignment != "Ship on Friday" {
			t.Fatalf("sent %+v, %v", req, err)
		}
		seen[req.ItemID] = true
	}
	if !seen["m1"] || !seen["m2"] {
		t.Fatalf("the text went to %v", seen)
	}
}

// TestRefusedBroadcastComesBack sends a text to everyone, which the host does not take.
func TestRefusedBroadcastComesBack(t *testing.T) {
	r, d := startControlDesk(t, protocol.MsgStudioControlReq)
	d.BroadcastText.Set("Ship on Friday")
	d.SendBroadcast(false)
	r.WaitUntil(5*time.Second, func() bool { return len(r.Host.Got(protocol.MsgStudioControlReq)) == 2 })
	r.WaitFor("text:the company is closed", 5*time.Second)
	r.Settle()
	if got := d.BroadcastText.GetUntracked(); got != "Ship on Friday" {
		t.Errorf("the field holds %q", got)
	}
	if r.Exists("text:Broadcast sent") {
		t.Error("the app says that what the host refused was sent")
	}
}

// TestRefusedCommandsComeBack writes to Ken, whose mission gets a note, and to Ada, who gets an order, and the host takes neither.
func TestRefusedCommandsComeBack(t *testing.T) {
	for _, c := range []struct{ to, kind string }{{"ken", protocol.MsgStudioControlReq}, {"ada", protocol.MsgStudioOrderReq}} {
		t.Run(c.to, func(t *testing.T) {
			r, d := startControlDesk(t, c.kind)
			emp := d.employee(t, c.to)
			d.SelectEmployee(emp)
			d.commandText.Set("Fix the login")
			d.sendInlineCommand(emp)
			r.WaitFor("text:the company is closed", 5*time.Second)
			r.Settle()
			if got := d.commandText.GetUntracked(); got != "Fix the login" {
				t.Errorf("the field holds %q", got)
			}
			if r.Exists("text:Command sent") {
				t.Error("the app says that what the host refused was sent")
			}
		})
	}
}

// TestALateMoveLeavesTheRoomOnScreen moves Ada and goes to Mia before the host has answered.
func TestALateMoveLeavesTheRoomOnScreen(t *testing.T) {
	for _, leave := range []bool{false, true} {
		r, d := startControlDesk(t, "")
		answer := make(chan struct{})
		r.Host.Answer(protocol.MsgStudioEmployReq, func(raw json.RawMessage) (any, string) {
			<-answer
			return raw, ""
		})
		d.SelectEmployee(d.employee(t, "ada"))
		d.MoveRoom.Set("ops")
		r.Settle()
		r.Press("id:studio-ctrl-move-apply")
		want := "ops"
		if leave {
			want = "design"
			d.SelectEmployee(d.employee(t, "mia"))
		}
		close(answer)
		r.WaitUntil(5*time.Second, func() bool { return !d.Deps.Game.Busy.GetUntracked() })
		r.Settle()
		if got := d.Deps.FocusRoom.GetUntracked(); got != want {
			t.Errorf("left for Mia: %v, the control room shows %q, want %q", leave, got, want)
		}
	}
}

// TestCommandStaysWithItsEmployee types for Ken and then chooses Mia.
func TestCommandStaysWithItsEmployee(t *testing.T) {
	_, d := startControlDesk(t, "")
	d.SelectEmployee(d.employee(t, "ken"))
	d.commandText.Set("Fix the login")
	d.SelectEmployee(d.employee(t, "ken"))
	if got := d.commandText.GetUntracked(); got != "Fix the login" {
		t.Errorf("choosing Ken again left %q", got)
	}
	d.SelectEmployee(d.employee(t, "mia"))
	if got := d.commandText.GetUntracked(); got != "" {
		t.Errorf("Mia is about to get %q", got)
	}
}

// TestRosterOrderIsStable builds the roster of a mission whose people share a name and a seat again and again.
func TestRosterOrderIsStable(t *testing.T) {
	now := time.Now()
	var items []protocol.BotItem
	for _, id := range []string{"a", "b", "c", "d", "e", "f"} {
		items = append(items, protocol.BotItem{ID: "m-" + id, BotID: id, Title: "Work", Status: protocol.BotItemInProgress, CreatedAt: now, UpdatedAt: now, Studio: &protocol.StudioMission{Phase: "building", Room: "engineering", Lead: "Sam"}})
	}
	order := func() []string {
		var ids []string
		for _, e := range BuildControlRoster(nil, items, nil, nil, OfficeFloors{}, 1, now) {
			ids = append(ids, e.ID)
		}
		return ids
	}
	first := order()
	if len(first) != len(items) {
		t.Fatalf("the roster has %v", first)
	}
	for range 50 {
		if got := order(); !slices.Equal(got, first) {
			t.Fatalf("the roster went from %v to %v", first, got)
		}
	}
}

// TestEveryQuestionIsAnswered answers a request of two questions, the second of which has more choices than a row holds.
func TestEveryQuestionIsAnswered(t *testing.T) {
	r, _, emp := startAskedEmployee(t, []protocol.SessionQuestionItem{
		{Header: "Color", Question: "Which color?", Options: options("Red", "Blue")},
		{Header: "Day", Question: "Which day?", Options: options("Mon", "Tue", "Wed", "Thu", "Fri")},
	}, false)
	r.Press("id:studio-ctrl-qopt-1")
	r.WaitFor("text:Which day?", 5*time.Second)
	if n := len(r.Host.Got(protocol.MsgSessionQuestionAnswerReq)); n != 0 {
		t.Fatalf("%d answers went out before the second question was answered", n)
	}
	// The second half of a double click lands on the question that took the place of the first.
	r.Press("id:studio-ctrl-qopt-1")
	r.Settle()
	if n := len(r.Host.Got(protocol.MsgSessionQuestionAnswerReq)); n != 0 {
		t.Fatal("a double click answered the second question as well")
	}
	r.Advance(state.CardGuard)
	r.Press("id:studio-ctrl-qopt-4")
	r.WaitUntil(5*time.Second, func() bool { return len(r.Host.Got(protocol.MsgSessionQuestionAnswerReq)) == 1 })
	var got protocol.QuestionAnswerRequest
	if err := json.Unmarshal(r.Host.Got(protocol.MsgSessionQuestionAnswerReq)[0], &got); err != nil || got.SessionID != emp.SessionID || got.Answers["Color"] != "Blue" || got.Answers["Day"] != "Fri" {
		t.Errorf("sent %+v, %v", got, err)
	}
}

// TestASecondEnterAnswersOnlyOneRequest keeps pressing Enter on the button that answered, long after the next request took its place.
func TestASecondEnterAnswersOnlyOneRequest(t *testing.T) {
	enterTwice := func(r *fakehost.App, button string) {
		r.Focus(button)
		r.Key("enter")
		r.Settle()
		r.Advance(state.CardGuard)
		r.Key("enter")
		r.Settle()
	}
	for _, button := range []string{"allow", "always", "deny"} {
		t.Run(button, func(t *testing.T) {
			r, d := startControlDesk(t, "")
			r.State.Sessions.Set([]protocol.SessionSnapshot{{ID: "s1", Title: "Ada's work", Provider: "codex", UpdatedAt: time.Now(), PendingPermissions: []protocol.SessionPermissionRequest{
				{ID: "p1", SessionID: "s1", ToolName: "Bash", Command: "ls"}, {ID: "p2", SessionID: "s1", ToolName: "Bash", Command: "rm -r build"},
			}}})
			i := slices.IndexFunc(d.Roster(), func(e ControlEmployee) bool { return e.SessionID == "s1" })
			d.SelectEmployee(d.Roster()[i])
			r.WaitFor("text:ls", 5*time.Second)
			r.Advance(state.CardGuard)
			enterTwice(r, "id:studio-ctrl-perm-"+button)
			r.WaitFor("text:rm -r build", 5*time.Second)
			r.WaitUntil(5*time.Second, func() bool { return len(r.Host.Got(protocol.MsgPermissionRespReq)) > 0 })
			got := r.Host.Got(protocol.MsgPermissionRespReq)
			var req protocol.PermissionResponseRequest
			if err := json.Unmarshal(got[0], &req); err != nil || len(got) != 1 || req.PermissionID != "p1" {
				t.Errorf("%d answers went out, the first %+v, %v", len(got), req, err)
			}
		})
	}
	t.Run("question", func(t *testing.T) {
		r, _, _ := startAskedEmployee(t, []protocol.SessionQuestionItem{
			{Header: "Color", Question: "Which color?", Options: options("Red", "Blue")},
			{Header: "Day", Question: "Which day?", Options: options("Mon", "Tue")},
		}, false)
		enterTwice(r, "id:studio-ctrl-qopt-1")
		r.WaitFor("text:Which day?", 5*time.Second)
		if r.Find("id:studio-ctrl-qopt-1").Focused {
			t.Error("the second question's answer has the focus of the first one's")
		}
		// An answer reaches the host on its own time.
		for range 20 {
			r.Settle()
			time.Sleep(10 * time.Millisecond)
		}
		if n := len(r.Host.Got(protocol.MsgSessionQuestionAnswerReq)); n != 0 {
			t.Error("a second Enter answered the second question as well")
		}
	})
}

// TestRefusedReplyStays writes an answer that the host does not take, and then chooses the same employee again.
func TestRefusedReplyStays(t *testing.T) {
	r, d, emp := startAskedEmployee(t, []protocol.SessionQuestionItem{{Header: "Name", Question: "What is it called?"}}, true)
	r.Type("id:studio-ctrl-reply-input", "Harbor")
	r.Press("id:studio-ctrl-reply-send")
	r.WaitFor("text:the company is closed", 5*time.Second)
	d.SelectEmployee(emp)
	r.Settle()
	if got := d.replyText.GetUntracked(); got != "Harbor" {
		t.Errorf("the field holds %q", got)
	}
}

func options(labels ...string) []protocol.SessionQuestionOption {
	var out []protocol.SessionQuestionOption
	for _, l := range labels {
		out = append(out, protocol.SessionQuestionOption{Label: l})
	}
	return out
}

// startAskedEmployee shows the card of a session that waits for the answers to questions.
func startAskedEmployee(t *testing.T, questions []protocol.SessionQuestionItem, refused bool) (*fakehost.App, *ControlDesk, ControlEmployee) {
	t.Helper()
	kind := ""
	if refused {
		kind = protocol.MsgSessionQuestionAnswerReq
	}
	r, d := startControlDesk(t, kind)
	r.State.Sessions.Set([]protocol.SessionSnapshot{{ID: "s1", Title: "Ada's work", Provider: "codex", UpdatedAt: time.Now(), PendingQuestions: []protocol.SessionQuestionRequest{{ID: "q1", SessionID: "s1", Kind: "question", Questions: questions}}}})
	i := slices.IndexFunc(d.Roster(), func(e ControlEmployee) bool { return e.SessionID == "s1" })
	if i < 0 {
		t.Fatal("the session is not on the roster")
	}
	emp := d.Roster()[i]
	d.SelectEmployee(emp)
	r.WaitFor("id:studio-ctrl-question-card", 5*time.Second)
	r.Advance(state.CardGuard)
	return r, d, emp
}

// TestFailedScanKeepsWhatWasFound looks for the notes of a project twice, and the second time the host cannot say.
func TestFailedScanKeepsWhatWasFound(t *testing.T) {
	kaji := func() protocol.Project { return protocol.Project{ID: "kaji", Name: "kaji", Path: "/kaji"} }
	var desk *OperationsDesk
	r := fakehost.Start(t, func(h *fakehost.Host) {
		h.Always(protocol.MsgFileContentSearchReq, map[string]any{"matches": []map[string]any{{"path": "main.go", "line": 3, "text": "finish this"}}})
	}, func(cx *core.Scope, s *state.AppState) core.Node {
		desk = NewOperationsDesk(cx, state.NewStudio(cx, s), kaji)
		return core.View{}
	})
	desk.Scan(false)
	r.WaitUntil(5*time.Second, func() bool { return !desk.Busy.GetUntracked() })
	if n := len(desk.Entries(1, kaji)); n != 1 {
		t.Fatalf("found %d notes", n)
	}
	r.Host.Answer(protocol.MsgFileContentSearchReq, func(json.RawMessage) (any, string) { return nil, "the disk is gone" })
	desk.Scan(false)
	r.WaitUntil(5*time.Second, func() bool { return !desk.Busy.GetUntracked() })
	if n := len(desk.Entries(1, kaji)); n != 1 {
		t.Errorf("%d notes are left after a scan that failed", n)
	}
}

// TestSeveralChoicesAreSentTogether answers a question that takes more than one of its options, and takes one back.
func TestSeveralChoicesAreSentTogether(t *testing.T) {
	r, _, _ := startAskedEmployee(t, []protocol.SessionQuestionItem{{Header: "Days", Question: "Which days?", MultiSelect: true, Options: options("Mon", "Tue", "Wed")}}, false)
	for _, i := range []string{"0", "1", "2", "1"} {
		r.Press("id:studio-ctrl-qopt-" + i)
		r.Settle()
		if n := len(r.Host.Got(protocol.MsgSessionQuestionAnswerReq)); n != 0 {
			t.Fatal("the first choice was sent alone")
		}
	}
	r.Press("id:studio-ctrl-qopt-send")
	r.WaitUntil(5*time.Second, func() bool { return len(r.Host.Got(protocol.MsgSessionQuestionAnswerReq)) == 1 })
	var got protocol.QuestionAnswerRequest
	if err := json.Unmarshal(r.Host.Got(protocol.MsgSessionQuestionAnswerReq)[0], &got); err != nil || got.Answers["Days"] != "Mon, Wed" {
		t.Errorf("sent %+v, %v", got, err)
	}
}

// strings.ToLower turns two letters outside ASCII into ASCII ones, the dotted capital I of Turkish and the Kelvin sign, so an ASCII query finds them too.
func TestMatchControlFindsLettersThatBecomeASCII(t *testing.T) {
	for _, tc := range []struct{ query, name string }{
		{"izmir", "\u0130zmir raporu"},
		{"Rapor", "\u0130zmir RAPORU"},
		{"diyar", "D\u0130YAR"},
		{"kde", "\u212aDE key"},
		{"izmir", "Ankara \u0130stanbul"},
	} {
		if got, want := MatchControl(ControlEmployee{Name: tc.name}, "", tc.query), strings.Contains(strings.ToLower(tc.name), strings.ToLower(tc.query)); got != want {
			t.Errorf("%q in %q = %v, want %v", tc.query, tc.name, got, want)
		}
	}
}

func TestOfficeQueueAndRosterLeaveOutAReplacedAttempt(t *testing.T) {
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	staff := []protocol.StudioEmployee{
		{ID: "emp-1", Name: "Mira", Room: "product", Level: 0, Seat: 0, Provider: "claude"},
		{ID: "emp-2", Name: "Ken", Room: "engineering", Level: 0, Seat: 1, Provider: "codex"},
	}
	bots := []protocol.Bot{
		{ID: "emp-1", Name: "Mira", HomeSessionID: "sess-1", Provider: "claude"},
		{ID: "bot-rest", Name: "Helper", HomeSessionID: "sess-bot", Provider: "gemini"},
	}
	items := []protocol.BotItem{
		{
			ID:        "it-stopped",
			BotID:     "emp-1",
			SessionID: "sess-1",
			Title:     "Old attempt",
			Status:    protocol.BotItemNeedsYou,
			CreatedAt: now.Add(-2 * time.Hour),
			UpdatedAt: now.Add(-2 * time.Hour),
			Studio:    &protocol.StudioMission{Room: "product", Phase: "stopped", Lead: "Mira"},
		},
		{
			ID:        "it-retry",
			BotID:     "emp-1",
			SessionID: "sess-1",
			Title:     "Retry attempt",
			Status:    protocol.BotItemInProgress,
			CreatedAt: now.Add(-time.Hour),
			UpdatedAt: now.Add(-time.Minute),
			Studio:    &protocol.StudioMission{Room: "product", Phase: "building", Lead: "Mira", Previous: "it-stopped"},
		},
	}
	sessions := []protocol.SessionSnapshot{
		{ID: "sess-1", Title: "Mission work", Status: protocol.SessionStatusRunning, Provider: "claude", UpdatedAt: now},
		{ID: "sess-bot", Title: "Resting bot", Status: protocol.SessionStatusIdle, Provider: "gemini", UpdatedAt: now},
		{ID: "sess-standalone", Title: "Standalone fix", Status: protocol.SessionStatusRunning, Provider: "codex", UpdatedAt: now},
	}

	// OfficeItems orders newest CreatedAt first; OfficeQueue drops stopped attempt replaced by retry.
	ordered := OfficeItems(items, "")
	if len(ordered) != 2 || ordered[0].ID != "it-retry" || ordered[1].ID != "it-stopped" {
		t.Fatalf("OfficeItems = %+v", ordered)
	}
	q := OfficeQueue(ordered)
	if len(q) != 1 || q[0].ID != "it-retry" {
		t.Fatalf("OfficeQueue = %+v, want only it-retry", q)
	}

	roster1 := BuildControlRoster(staff, items, bots, sessions, OfficeFloors{}, 2, now)
	roster2 := BuildControlRoster(staff, items, bots, sessions, OfficeFloors{}, 2, now)
	if len(roster1) != 4 {
		t.Fatalf("BuildControlRoster len = %d, want 4", len(roster1))
	}
	if !equalControlEmployees(roster1, roster2) {
		t.Fatal("equalControlEmployees returned false for identical rosters")
	}
	roster2[0].TaskLabel = "Changed"
	if equalControlEmployees(roster1, roster2) {
		t.Fatal("equalControlEmployees returned true after TaskLabel mutation")
	}
}

func TestRosterPrefersTheMissionCreatedLast(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	staff := []protocol.StudioEmployee{
		{ID: "emp-1", Name: "Alice", Room: "engineering", Level: 0, Seat: 0, Provider: "claude"},
	}
	// Two equal-priority, equal-UpdatedAt items: newer CreatedAt must win (matching OfficeItems order).
	items := []protocol.BotItem{
		{
			ID: "m-older-created", BotID: "emp-1", Title: "Older Created",
			Status: protocol.BotItemInProgress, CreatedAt: now.Add(-10 * time.Minute), UpdatedAt: now,
			Studio: &protocol.StudioMission{Phase: "building", Lead: "Alice", Room: "engineering"},
		},
		{
			ID: "m-newer-created", BotID: "emp-1", Title: "Newer Created",
			Status: protocol.BotItemInProgress, CreatedAt: now.Add(-5 * time.Minute), UpdatedAt: now,
			Studio: &protocol.StudioMission{Phase: "building", Lead: "Alice", Room: "engineering"},
		},
	}
	got := BuildControlRoster(staff, items, nil, nil, OfficeFloors{}, protocol.StudioFloors, now)
	if len(got) != 1 || got[0].MissionID != "m-newer-created" {
		t.Fatalf("got %+v, want MissionID=m-newer-created", got)
	}
}

func TestBroadcastNeedsEveryRecipient(t *testing.T) {
	for _, outcomes := range [][]bool{{false, true}, {true, false}, {true, true}, {false, false}} {
		var results []bool
		b := broadcastResult{done: func(ok bool) { results = append(results, ok) }}
		b.finish(outcomes[0])
		b.expect(2)
		if len(results) != 0 {
			t.Fatal("announced delivery before the last reply")
		}
		b.finish(outcomes[1])
		if len(results) != 1 || results[0] != (outcomes[0] && outcomes[1]) {
			t.Fatalf("replies %v produced %v", outcomes, results)
		}
	}
}
