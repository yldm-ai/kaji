//go:build !js

package store

import (
	"bytes"
	"log"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// One record that does not parse must not hide the others, nor be changed or dropped.
func TestUnreadableRecordLeavesTheOthersListed(t *testing.T) {
	home := t.TempDir()
	st, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"good", "bad"} {
		if _, err := st.SaveProject(protocol.Project{ID: id, Name: id, Path: "/work/" + id}); err != nil {
			t.Fatal(err)
		}
		if _, err := st.SaveWorkspace(protocol.Workspace{ID: id, ProjectID: id, Cwd: "/work/" + id}); err != nil {
			t.Fatal(err)
		}
		if _, err := st.SaveSession(protocol.SessionSnapshot{ID: id, WorkspaceID: id, Cwd: "/work/" + id}); err != nil {
			t.Fatal(err)
		}
	}
	const broken = `{"id":"bad","title":"cut o`
	tables := []string{"projects", "workspaces", "sessions"}
	for _, table := range tables {
		if _, err := st.db.Exec(`UPDATE `+table+` SET data = ? WHERE id = 'bad'`, broken); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	if st, err = Open(home); err != nil {
		t.Fatal("a damaged record keeps the database from opening: ", err)
	}
	defer st.Close()
	if list, err := st.ListProjects(); err != nil || len(list) != 1 || list[0].ID != "good" {
		t.Fatalf("projects = %+v, %v", list, err)
	}
	if list, err := st.ListWorkspaces(true); err != nil || len(list) != 1 || list[0].ID != "good" {
		t.Fatalf("workspaces = %+v, %v", list, err)
	}
	if list, err := st.ListSessions("", true); err != nil || len(list) != 1 || list[0].ID != "good" {
		t.Fatalf("sessions = %+v, %v", list, err)
	}
	if _, _, err := st.GetProject("bad"); err == nil {
		t.Fatal("reading the damaged project itself must fail")
	}
	if _, _, err := st.GetWorkspace("bad"); err == nil {
		t.Fatal("reading the damaged workspace itself must fail")
	}
	if _, _, err := st.GetSession("bad"); err == nil {
		t.Fatal("reading the damaged session itself must fail")
	}
	for _, table := range tables {
		var raw string
		if err := st.db.QueryRow(`SELECT data FROM ` + table + ` WHERE id = 'bad'`).Scan(&raw); err != nil || raw != broken {
			t.Fatalf("the damaged row in %s became %q, %v", table, raw, err)
		}
	}
	// Whoever asks whether every session has stopped must hear that one is unknown.
	if _, err := ReadStoppedSessions(home); err == nil {
		t.Fatal("a stopped daemon's sessions were listed without the damaged one")
	}
}

func TestScanNamesWhatTheListsLeaveOut(t *testing.T) {
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.SaveWorkspace(protocol.Workspace{ID: "ws", ProjectID: "proj", Cwd: "/work/tree", Archived: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.Exec(`UPDATE workspaces SET data = ''`); err != nil {
		t.Fatal(err)
	}
	list, unreadable, err := st.ScanWorkspaces(true)
	if err != nil || len(list) != 0 || len(unreadable) != 1 || unreadable[0] != (UnreadableRow{ID: "ws", ParentID: "proj", Cwd: "/work/tree"}) {
		t.Fatalf("scan = %+v, %+v, %v", list, unreadable, err)
	}
	if _, unreadable, err := st.ScanWorkspaces(false); err != nil || len(unreadable) != 0 {
		t.Fatalf("an archived workspace showed up among the active ones: %+v, %v", unreadable, err)
	}
}

// A session goes on although the record of its workspace is damaged.
func TestSessionOfAnUnreadableWorkspaceIsStillSaved(t *testing.T) {
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.SaveWorkspace(protocol.Workspace{ID: "ws", Cwd: "/work/tree"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.Exec(`UPDATE workspaces SET data = '{'`); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveSession(protocol.SessionSnapshot{ID: "session", WorkspaceID: "ws", Title: "Fix the parser"}); err != nil {
		t.Fatal(err)
	}
}

// The same holds for schedules, their runs, boards, cards and plugins.
func TestUnreadableRowLeavesTheOtherSchedulesBoardsAndPluginsListed(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	const broken = `{"id":"bad","name":"cut o`
	for _, id := range []string{"good", "bad"} {
		if _, err := st.SaveSchedule(protocol.Schedule{ID: id}); err != nil {
			t.Fatal(err)
		}
		if err := st.SaveScheduleRun(protocol.ScheduleRun{ID: id, ScheduleID: "good"}); err != nil {
			t.Fatal(err)
		}
		if _, err := st.SaveBoard(protocol.Board{ID: id, ProjectID: "project"}); err != nil {
			t.Fatal(err)
		}
		if _, err := st.SaveBoardCard(protocol.BoardCard{ID: id, BoardID: "good", SessionID: "session"}); err != nil {
			t.Fatal(err)
		}
		if err := st.SavePlugin(protocol.PluginManifest{ID: id}); err != nil {
			t.Fatal(err)
		}
	}
	tables := []string{"schedules", "schedule_runs", "boards", "board_cards", "plugins"}
	for _, table := range tables {
		if _, err := st.db.Exec(`UPDATE `+table+` SET data = ? WHERE id = 'bad'`, broken); err != nil {
			t.Fatal(err)
		}
	}
	st.cache.clearAll()
	var logged bytes.Buffer
	log.SetOutput(&logged)
	defer log.SetOutput(os.Stderr)
	// Twice, as the second reading comes from the cache where there is one.
	for range 2 {
		schedules, err := st.ListSchedules()
		if err != nil || len(schedules) != 1 || schedules[0].ID != "good" {
			t.Errorf("schedules = %+v, %v", schedules, err)
		}
		runs, err := st.ListScheduleRuns("good", 0)
		if err != nil || len(runs) != 1 || runs[0].ID != "good" {
			t.Errorf("schedule runs = %+v, %v", runs, err)
		}
		for _, project := range []string{"", "project"} {
			boards, err := st.ListBoards(project)
			if err != nil || len(boards) != 1 || boards[0].ID != "good" {
				t.Errorf("boards of %q = %+v, %v", project, boards, err)
			}
		}
		cards, err := st.ListBoardCards("good")
		if err != nil || len(cards) != 1 || cards[0].ID != "good" {
			t.Errorf("cards = %+v, %v", cards, err)
		}
		cards, err = st.BoardCardsForSession("session")
		if err != nil || len(cards) != 1 || cards[0].ID != "good" {
			t.Errorf("cards of the session = %+v, %v", cards, err)
		}
		plugins, err := st.ListPlugins()
		if err != nil || len(plugins) != 1 || plugins[0].ID != "good" {
			t.Errorf("plugins = %+v, %v", plugins, err)
		}
	}
	for _, table := range tables {
		if n := strings.Count(logged.String(), "left out "+table+" bad,"); n != 1 {
			t.Errorf("%s: logged %d times", table, n)
		}
		var raw string
		if err := st.db.QueryRow(`SELECT data FROM ` + table + ` WHERE id = 'bad'`).Scan(&raw); err != nil || raw != broken {
			t.Errorf("the damaged row in %s became %q, %v", table, raw, err)
		}
	}
}

// A rule that cannot be removed goes on letting its person in.
func TestDamagedAccessRuleDoesNotKeepTheOthers(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	// The rule "good" was added again by an earlier version, which left its row the first ID.
	for i, row := range [][2]string{{"bad", `{"id":"bad","botId":"bo`}, {"first", `{"id":"good","botId":"bot"}`}, {"other", `{"id":"other","botId":"bot"}`}} {
		if _, err := st.db.Exec(`INSERT INTO bot_access_rules(id, bot_id, source, principal, data, added_at) VALUES (?, 'bot', 'slack', ?, ?, ?)`, row[0], row[0], row[1], i); err != nil {
			t.Fatal(err)
		}
	}
	for _, step := range []struct {
		remove string
		left   []string
	}{{"good", []string{"bad", "other"}}, {"other", []string{"bad"}}, {"bad", nil}} {
		if err := st.DeleteBotAccessRule(step.remove); err != nil {
			t.Errorf("remove %s: %v", step.remove, err)
		}
		if ids := idsIn(t, st, "bot_access_rules"); !slices.Equal(ids, step.left) {
			t.Errorf("rules left without %s: %v, want %v", step.remove, ids, step.left)
		}
	}
	if err := st.DeleteBotAccessRule("bad"); err == nil {
		t.Error("removing a rule that is gone reported nothing")
	}
}

func TestDamagedReviewRunLeavesTheOthersListed(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for _, status := range []protocol.ReviewStatus{protocol.ReviewStatusDone, protocol.ReviewStatusRunning} {
		for _, id := range []string{"bad-", "good-"} {
			if _, err := st.SaveReviewRun(protocol.ReviewRun{ID: id + string(status), WorkspaceID: "ws", Status: status, SendPending: status == protocol.ReviewStatusDone}); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err := st.db.Exec(`UPDATE review_runs SET data = '{"sendPending":true,"id":"ba' WHERE id LIKE 'bad-%'`); err != nil {
		t.Fatal(err)
	}
	check := func(what string, want []string, runs []protocol.ReviewRun, err error) {
		t.Helper()
		var ids []string
		for _, r := range runs {
			ids = append(ids, r.ID)
		}
		if slices.Sort(ids); err != nil || !slices.Equal(ids, want) {
			t.Errorf("%s = %v, %v; want %v", what, ids, err, want)
		}
	}
	runs, err := st.ListPendingReviewSends()
	check("runs waiting to send", []string{"good-done"}, runs, err)
	runs, err = st.ListRunningReviewRuns()
	check("running runs", []string{"good-running"}, runs, err)
	runs, err = st.ListReviewRuns("ws", 10)
	check("runs of the workspace", []string{"good-done", "good-running"}, runs, err)
}

// A fork asks for both, and goes on without its checkpoints and its history when the answer is an error.
func TestDamagedTimelineItemLeavesTheOthersToAFork(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.SaveSession(protocol.SessionSnapshot{ID: "s", WorkspaceID: "ws", Epoch: 1}); err != nil {
		t.Fatal(err)
	}
	for _, turn := range []string{"bad", "good"} {
		if _, err := st.AppendTimelineRow("s", 1, protocol.TimelineItem{Type: protocol.TimelineUserMessage, TurnID: turn, Text: "Go on", CheckpointRef: "ref-" + turn}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.db.Exec(`UPDATE timeline_rows SET item_json = '{"type":"user_message","checkpointRef":"ref-b' WHERE turn_id = 'bad'`); err != nil {
		t.Fatal(err)
	}
	if list, err := st.ListTimelineCheckpoints("s"); err != nil || len(list) != 1 || list[0].TurnID != "good" || list[0].CheckpointRef != "ref-good" {
		t.Errorf("checkpoints = %+v, %v", list, err)
	}
	if ok, err := st.HasHandoffableTimelineRow("s"); err != nil || !ok {
		t.Errorf("a session with a message has nothing to hand over: %v, %v", ok, err)
	}
	if _, err := st.db.Exec(`DELETE FROM timeline_rows WHERE turn_id = 'good'`); err != nil {
		t.Fatal(err)
	}
	if ok, err := st.HasHandoffableTimelineRow("s"); err != nil || ok {
		t.Errorf("a session with only a damaged message has something to hand over: %v, %v", ok, err)
	}
}

// A damaged record cannot run, so it keeps neither an import from stopping the rest nor a start from taking up the runs that were under way.
func TestDamagedRecordsDoNotKeepTheOthersFromStopping(t *testing.T) {
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	must := func(_ any, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"good", "bad"} {
		must(st.SaveSchedule(protocol.Schedule{ID: id, Name: id, Cron: "0 3 * * *"}))
		must(st.SaveBot(protocol.Bot{ID: id, Handle: id, Name: id}))
		must(st.SaveBotItem(protocol.BotItem{ID: id, BotID: id, Status: protocol.BotItemPlanned}))
		must(st.SaveBoard(protocol.Board{ID: id, Name: id, AutoRun: protocol.BoardAutoRun{Enabled: true}}))
		must(st.SaveSession(protocol.SessionSnapshot{ID: id, Cwd: "/work", QueuedMessages: []protocol.QueuedMessage{{ID: "q", Text: "queued"}}, Goal: &protocol.SessionGoal{Objective: "finish", Status: protocol.GoalActive}}))
		must(st.SaveWorkflow(protocol.WorkflowSpec{ID: id, Name: id, Trigger: "cron:0 3 * * *"}))
		must(nil, st.SaveWorkflowRun(protocol.WorkflowRun{ID: id, WorkflowID: id, Status: "running"}))
	}
	tables := []string{"schedules", "bots", "bot_items", "boards", "sessions", "workflows", "workflow_runs"}
	const broken = `{"id":"bad","title":"cut o`
	for _, table := range tables {
		must(st.db.Exec(`UPDATE `+table+` SET data = ? WHERE id = 'bad'`, broken))
	}

	if runs, err := st.ListUnfinishedWorkflowRuns(""); err != nil || len(runs) != 1 || runs[0].ID != "good" {
		t.Errorf("unfinished runs = %+v, %v", runs, err)
	}
	stopped, err := st.StopOwnWork()
	if err != nil {
		t.Fatal(err)
	}
	if want := (Stopped{Schedules: 1, Bots: 1, Boards: 1, Goals: 1, Messages: 1, WorkflowRuns: 1, Workflows: 1}); stopped != want {
		t.Errorf("stopped = %+v, want %+v", stopped, want)
	}
	for _, table := range tables {
		var raw string
		if err := st.db.QueryRow(`SELECT data FROM ` + table + ` WHERE id = 'bad'`).Scan(&raw); err != nil || raw != broken {
			t.Errorf("the damaged row in %s became %q, %v", table, raw, err)
		}
	}
}

// One damaged record neither hides the failed runs in the inbox, nor keeps projects from their teams.
func TestDamagedRunAndGroupLeaveTheOthers(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.SaveWorkflow(protocol.WorkflowSpec{ID: "flow", Name: "flow"}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"bad", "good"} {
		if err := st.SaveWorkflowRun(protocol.WorkflowRun{ID: id, WorkflowID: "flow", Unseen: true}); err != nil {
			t.Fatal(err)
		}
		if _, err := st.SaveBotGroup(protocol.BotGroup{ID: id, Name: id, MemberBotIDs: []string{"bot"}, ProjectID: new("project-" + id)}); err != nil {
			t.Fatal(err)
		}
	}
	for _, table := range []string{"workflow_runs", "bot_groups"} {
		if _, err := st.db.Exec(`UPDATE ` + table + ` SET data = '{"id":"bad","na' WHERE id = 'bad'`); err != nil {
			t.Fatal(err)
		}
	}
	for _, workflow := range []string{"", "flow"} {
		if runs, err := st.ListUnseenWorkflowRuns(workflow); err != nil || len(runs) != 1 || runs[0].ID != "good" {
			t.Errorf("unseen runs of %q = %+v, %v", workflow, runs, err)
		}
	}
	if team, err := st.ProjectTeam("project-good"); err != nil || team.ID != "good" {
		t.Errorf("team = %+v, %v", team, err)
	}
	if _, err := st.SaveBotGroup(protocol.BotGroup{ID: "new", Name: "new", MemberBotIDs: []string{"bot"}, ProjectID: new("project-new")}); err != nil {
		t.Errorf("make another team: %v", err)
	}
}

// The other devices and invitations stay listed, and the damaged ones can be removed.
func TestDamagedDeviceLeavesTheOthersListed(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	now := time.Now()
	for i, id := range []string{"good", "bad"} {
		if err := st.CreateInvitation(protocol.PairingInvitation{ID: "phone-" + id, ExpiresAt: now.Add(time.Hour)}, "token-"+id); err != nil {
			t.Fatal(err)
		}
		if _, err := st.RedeemInvitation("token-"+id, protocol.AccessPrincipal{ID: id, Name: id, CreatedAt: now.Add(time.Duration(i) * time.Second)}, "secret-"+id, now); err != nil {
			t.Fatal(err)
		}
		if err := st.CreateInvitation(protocol.PairingInvitation{ID: id, ExpiresAt: now.Add(time.Hour)}, "open-"+id); err != nil {
			t.Fatal(err)
		}
	}
	for _, table := range []string{"access_principals", "access_invitations"} {
		if _, err := st.db.Exec(`UPDATE ` + table + ` SET data = '{"id":"bad","na' WHERE id = 'bad'`); err != nil {
			t.Fatal(err)
		}
	}
	st.cache.clearAll()
	for range 2 {
		if list, err := st.ListPrincipals(); err != nil || len(list) != 1 || list[0].ID != "good" {
			t.Errorf("devices = %+v, %v", list, err)
		}
	}
	if list, err := st.FleetDevices(); err != nil || len(list) != 1 || list[0].ID != "good" {
		t.Errorf("devices of the fleet = %+v, %v", list, err)
	}
	if list, err := st.ListInvitations(now); err != nil || len(list) != 1 || list[0].ID != "good" {
		t.Errorf("invitations = %+v, %v", list, err)
	}
	if ok, err := st.RevokePrincipal("bad"); err != nil || !ok {
		t.Errorf("remove the damaged device: %v, %v", ok, err)
	}
	if ids := idsIn(t, st, "access_principals"); !slices.Equal(ids, []string{"good"}) {
		t.Errorf("devices left: %v", ids)
	}
}

// The task ledger goes on without a damaged record, here and with the daemons that copy it, but the record itself is not taken for one that does not exist.
func TestLedgerGoesOnWithoutADamagedTask(t *testing.T) {
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for _, id := range []string{"a", "bad", "b", "c"} {
		if err := st.SaveTaskRecord(protocol.TaskRecord{ServerID: "own", ID: id, SessionID: "se-" + id}); err != nil {
			t.Fatal(err)
		}
	}
	const broken = `{"id":"bad","title":"cut o`
	if _, err := st.db.Exec(`UPDATE task_records SET data = ? WHERE id = 'bad'`, broken); err != nil {
		t.Fatal(err)
	}
	st.cache.clearAll()
	ids := func(records []protocol.TaskRecord) string {
		var out []string
		for _, r := range records {
			out = append(out, r.ID)
		}
		slices.Sort(out)
		return strings.Join(out, " ")
	}
	// Twice, as the second reading comes from the cache where there is one.
	for range 2 {
		if records, err := st.TaskRecords(); err != nil || ids(records) != "a b c" {
			t.Errorf("all tasks = %q, %v", ids(records), err)
		}
		if records, err := st.OwnTaskRecords("own"); err != nil || ids(records) != "a b c" {
			t.Errorf("own tasks = %q, %v", ids(records), err)
		}
		if _, ok, err := st.TaskRecord("own", "bad"); err == nil {
			t.Errorf("reading the damaged task itself must fail, found = %v", ok)
		}
		if _, ok, err := st.TaskRecordOfSession("own", "se-bad"); err == nil {
			t.Errorf("reading the task of its session must fail, found = %v", ok)
		}
	}
	// A page shorter than asked for is the last one.
	page, revs, err := st.TaskRecordsAfter("own", 0, 2)
	if err != nil || ids(page) != "a b" || len(revs) != 2 {
		t.Fatalf("first page = %q %v, %v", ids(page), revs, err)
	}
	if page, _, err = st.TaskRecordsAfter("own", revs[1], 2); err != nil || ids(page) != "c" {
		t.Fatalf("second page = %q, %v", ids(page), err)
	}
	var raw string
	if err := st.db.QueryRow(`SELECT data FROM task_records WHERE id = 'bad'`).Scan(&raw); err != nil || raw != broken {
		t.Errorf("the damaged task became %q, %v", raw, err)
	}
}
