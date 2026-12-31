//go:build !js

package store

import (
	"bytes"
	"errors"
	"log"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// A list says in the log which row it leaves out, once, and still returns the others.
func TestListsNameTheRowsTheyLeaveOut(t *testing.T) {
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	insert := func(query, id, data string) {
		t.Helper()
		if _, err := st.db.Exec(query, id, data); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		table, insert string
		list          func() (int, error)
	}{
		{"finish_subscriptions", `INSERT INTO finish_subscriptions(id, caller_session_id, child_session_id, data, updated_at) VALUES (?1, '', '', ?2, 1)`, func() (int, error) { l, err := st.ListFinishSubscriptions(); return len(l), err }},
		{"remote_subagents", `INSERT INTO remote_subagents(ref, data) VALUES (?1, ?2)`, func() (int, error) { l, err := st.ListRemoteSubagents(); return len(l), err }},
		{"swarms", `INSERT INTO swarms(id, data) VALUES (?1, ?2)`, func() (int, error) { l, err := st.ListSwarms(); return len(l), err }},
		{"parent_questions", `INSERT INTO parent_questions(id, asker_session_id, parent_session_id, data, updated_at) VALUES (?1, '', '', ?2, 1)`, func() (int, error) { l, err := st.ListParentQuestions(); return len(l), err }},
		{"swarm_events", `INSERT INTO swarm_events(id, swarm_id, caller_session_id, data) VALUES (?1, 'sw', '', ?2)`, func() (int, error) {
			l, err := st.ListSwarmEvents(protocol.SwarmEventsRequest{})
			return len(l), err
		}},
		{"bots", `INSERT INTO bots(id, handle, data, updated_at) VALUES (?1, ?1, ?2, 1)`, func() (int, error) { l, err := st.ListBots(); return len(l), err }},
		{"bot_items", `INSERT INTO bot_items(id, bot_id, status, data, updated_at) VALUES (?1, 'b', 'planned', ?2, 1)`, func() (int, error) {
			l, err := st.ListBotItems(protocol.BotItemListRequest{BotID: "b"})
			return len(l), err
		}},
		{"bot_suggestions", `INSERT INTO bot_suggestions(id, bot_id, status, data, updated_at) VALUES (?1, 'b', 'open', ?2, 1)`, func() (int, error) { l, err := st.ListBotSuggestions("b", false); return len(l), err }},
		{"bot_groups", `INSERT INTO bot_groups(id, name, data, updated_at) VALUES (?1, '', ?2, 1)`, func() (int, error) { l, err := st.ListBotGroups(); return len(l), err }},
		{"bot_group_messages", `INSERT INTO bot_group_messages(id, group_id, data, created_at) VALUES (?1, 'g', ?2, 1)`, func() (int, error) { l, err := st.ListBotGroupMessages("g", 0); return len(l), err }},
		{"bot_access_rules", `INSERT INTO bot_access_rules(id, bot_id, source, principal, data, added_at) VALUES (?1, 'b', '', ?1, ?2, 1)`, func() (int, error) { l, err := st.ListBotAccessRules("b"); return len(l), err }},
		{"bot_connectors", `INSERT INTO bot_connectors(id, bot_id, kind, data, updated_at) VALUES (?1, 'b', '', ?2, 1)`, func() (int, error) { l, err := st.ListBotConnectors("b"); return len(l), err }},
		{"session_profiles", `INSERT INTO session_profiles(id, data, updated_at) VALUES (?1, ?2, 1)`, func() (int, error) { l, err := st.ListProfiles(); return len(l), err }},
		{"workflows", `INSERT INTO workflows(id, data, updated_at) VALUES (?1, ?2, 1)`, func() (int, error) { l, err := st.ListWorkflows(); return len(l), err }},
		{"workflow_runs", `INSERT INTO workflow_runs(id, workflow_id, data, started_at) VALUES (?1, 'w', ?2, 1)`, func() (int, error) { l, err := st.ListUnfinishedWorkflowRuns(""); return len(l), err }},
		{"connected_hosts", `INSERT INTO connected_hosts(id, data, updated_at) VALUES (?1, ?2, 1)`, func() (int, error) { l, err := st.ListConnectedHosts(); return len(l), err }},
		{"push_devices", `INSERT INTO push_devices(token, data, registered_at) VALUES (?1, ?2, 1)`, func() (int, error) { l, err := st.ListPushDevices(); return len(l), err }},
		{"mcp_servers", `INSERT INTO mcp_servers(scope, scope_id, name, disabled, config, updated_at) VALUES ('daemon', '', ?1, 0, ?2, 1)`, func() (int, error) { l, err := st.ListMcpServers(protocol.SecretScopeDaemon, ""); return len(l), err }},
		{"saved_prompts", `INSERT INTO saved_prompts(id, name, data, updated_at) VALUES (?1, ?1, ?2, 1)`, func() (int, error) { l, err := st.ListSavedPrompts(); return len(l), err }},
		{"arena_results", `INSERT INTO arena_results(group_id, project_id, decided_at, data) VALUES (?1, 'p', 1, ?2)`, func() (int, error) { l, err := st.ArenaResults("p"); return len(l), err }},
		{"prompt_uses", `INSERT INTO prompt_uses(id, prompt, session_id, at, data) VALUES (?1, 'greet', '', 1, ?2)`, func() (int, error) { l, err := st.PromptUses("greet", "", ""); return len(l), err }},
		{"restacks", `INSERT INTO restacks(id, workspace_id, status, data, created_at) VALUES (?1, 'w', 'pending', ?2, 1)`, func() (int, error) { l, err := st.ListPendingRestacks(); return len(l), err }},
		{"review_notes", `INSERT INTO review_notes(id, workspace_id, data, created_at) VALUES (?1, 'w', ?2, 1)`, func() (int, error) { l, err := st.ListReviewNotes("w"); return len(l), err }},
		{"session_moves", `INSERT INTO session_moves(id, session_id, data, updated_at) VALUES (?1, 's', ?2, 1)`, func() (int, error) { l, err := st.ListSessionMoves(10); return len(l), err }},
		{"webhook_log", `INSERT INTO webhook_log(seq, endpoint_id, at, data) VALUES (?1, 'e', 1, ?2)`, func() (int, error) { l, err := st.WebhookLog("e", time.Unix(0, 1)); return len(l), err }},
		{"workspace_cleanup_runs", `INSERT INTO workspace_cleanup_runs(id, started_at, data) VALUES (?1, 1, ?2)`, func() (int, error) { l, err := st.ListWorkspaceCleanupRuns(); return len(l), err }},
		{"session_pr_refs", `INSERT INTO session_pr_refs(session_id, url, data, updated_at) VALUES ('s', ?1, ?2, 1)`, func() (int, error) {
			l, err := st.ListSessionPRRefs("s")
			all, allErr := st.ListSessionPRRefs("")
			if len(all) != len(l) {
				t.Errorf("session_pr_refs: %d links of the session, %d of all", len(l), len(all))
			}
			if bad, err := st.UnreadableSessionPRRefs("s"); err != nil || !slices.Equal(bad, []string{"4712"}) {
				t.Errorf("unreadable links = %q, %v", bad, err)
			}
			return len(l), errors.Join(err, allErr)
		}},
	} {
		// The status is what ListUnfinishedWorkflowRuns looks for, and none of the records has a number for its ID.
		good := `{"status":"running"}`
		if c.table == "webhook_log" || c.table == "session_pr_refs" {
			// Their status is no text.
			good = `{}`
		}
		insert(c.insert, "4711", good)
		insert(c.insert, "4712", `{"id":7,"status":"running","sessionId":7,"swarmId":7,"token":7,"groupId":7,"type":7,"reason":7}`)
		var logged bytes.Buffer
		log.SetOutput(&logged)
		for range 2 {
			if n, err := c.list(); err != nil || n != 1 {
				t.Errorf("%s: %d rows, %v; want the one that parses", c.table, n, err)
			}
		}
		log.SetOutput(os.Stderr)
		out, name := logged.String(), "4712"
		switch c.table {
		case "push_devices":
			// Its key is a token.
			name = "2"
		case "mcp_servers":
			name = "daemon/4712"
		case "session_pr_refs":
			name = "s 4712"
		}
		if strings.Count(out, "\n") != 1 || !strings.Contains(out, "left out "+c.table+" "+name+",") {
			t.Errorf("%s: the log says %q", c.table, out)
		}
	}
}

// A subagent on another host that is still to be stopped is not forgotten with its record.
func TestAStopOutlivesADamagedRecord(t *testing.T) {
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for ref, data := range map[string]string{
		"far/stop":    `{"serverId":7,"sessionId":"stop","leadSessionId":"lead","title":7,"lastPrompt":"count","stopWantedAt":"2026-12-30T10:00:00Z","stopAskedIn":"lead"}`,
		"far/runs":    `{"serverId":"far","sessionId":"runs","leadSessionId":"lead","title":7}`,
		"far/no-lead": `{"serverId":"far","sessionId":"no-lead","leadSessionId":7,"stopWantedAt":"2026-12-30T10:00:00Z"}`,
		"far/cut-off": `{"serverId":"far","sessionId":"cut-off","leadSessionId":"lead","stopWantedAt":"2026-12-`,
	} {
		if _, err := st.db.Exec(`INSERT INTO remote_subagents(ref, data) VALUES (?, ?)`, ref, data); err != nil {
			t.Fatal(err)
		}
	}
	list, err := st.ListRemoteSubagents()
	if err != nil || len(list) != 1 {
		t.Fatalf("list = %+v, %v; want the one to stop", list, err)
	}
	if got := list[0]; got.Ref() != "far/stop" || got.LeadSessionID != "lead" || got.StopAskedIn != "lead" || got.LastPrompt != "count" || got.StopWantedAt == nil {
		t.Errorf("the stop is %+v", got)
	}
}

// A subscription of an older daemon lacks fields and one of a newer daemon has more. Both are read, and what this daemon knows of them is kept.
func TestFinishSubscriptionOfAnotherVersion(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.db.Exec(`INSERT INTO finish_subscriptions(id, caller_session_id, child_session_id, data, updated_at) VALUES
		('old', 'lead', 'far/a', '{"id":"old","callerSessionId":"lead","childSessionId":"far/a","reportedTurnId":"t1","createdAt":"2026-12-30T10:00:00Z","remote":{"serverId":"far","sessionId":"a"}}', 1),
		('new', 'lead', 'far/b', '{"id":"new","callerSessionId":"lead","childSessionId":"far/b","laterTurnId":"t2","toldPermissions":["p1"],"notKnownYet":{"a":[1]},"createdAt":"2026-12-30T10:00:00Z","remote":{"serverId":"far","sessionId":"b"}}', 2)`); err != nil {
		t.Fatal(err)
	}
	subs, err := st.ListFinishSubscriptions()
	if err != nil || len(subs) != 2 {
		t.Fatalf("%d subscriptions, %v", len(subs), err)
	}
	if s := subs[0]; s.ReportedTurnID != "t1" || s.LaterTurnID != "" || s.ToldPermissions != nil || s.Remote == nil {
		t.Errorf("the older one: %+v", s)
	}
	if s := subs[1]; s.LaterTurnID != "t2" || len(s.ToldPermissions) != 1 || s.Remote == nil || s.Remote.SessionID != "b" {
		t.Errorf("the newer one: %+v", s)
	}
}

// TestAConversationStaysReadableWithADamagedRow damages one row of a conversation. It must take neither the others nor a search with it, and a page must still tell where the next one begins.
func TestAConversationStaysReadableWithADamagedRow(t *testing.T) {
	home := t.TempDir()
	st, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveSession(protocol.SessionSnapshot{ID: "s", Cwd: "/work"}); err != nil {
		t.Fatal(err)
	}
	for _, item := range []protocol.TimelineItem{
		{Type: protocol.TimelineUserMessage, ID: "p1", TurnID: "t1", Text: "fix the harbour"},
		{Type: protocol.TimelineAssistantMessage, ID: "a1", TurnID: "t1", Text: "the harbour is fixed"},
		{Type: protocol.TimelineUserMessage, ID: "p2", TurnID: "t2", Text: "paint the harbour"},
		{Type: protocol.TimelineAssistantMessage, ID: "a2", TurnID: "t2", Text: "the harbour is painted"},
	} {
		if _, err := st.AppendTimelineRow("s", 1, item); err != nil {
			t.Fatal(err)
		}
		if _, err := st.UpsertProviderSubagentRow("s", "sub", item); err != nil {
			t.Fatal(err)
		}
	}
	for _, table := range []string{"timeline_rows", "provider_subagent_rows"} {
		if _, err := st.db.Exec(`UPDATE ` + table + ` SET item_json = '{"type":"user_mess' WHERE seq = 3`); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	if st, err = Open(home); err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	check := func(what string, rows []protocol.TimelineRow, err error, seqs ...int64) {
		t.Helper()
		var got []int64
		for _, r := range rows {
			got = append(got, r.Sequence)
			if damaged := r.Sequence == 3; damaged != (r.Item.Type == protocol.TimelineNotification) || r.Item.Text == "" {
				t.Errorf("%s: row %d is %+v", what, r.Sequence, r.Item)
			}
		}
		if err != nil || !slices.Equal(got, seqs) {
			t.Errorf("%s: rows %v, %v, want %v", what, got, err, seqs)
		}
	}
	rows, more, last, err := st.FetchTimeline("s", 0, 200, true)
	check("all", rows, err, 1, 2, 3, 4)
	if more || last != 4 {
		t.Errorf("all: more = %v, last = %d", more, last)
	}
	rows, more, _, err = st.FetchTimeline("s", 2, 1, false)
	if check("a page with nothing else", rows, err, 3); !more {
		t.Error("the page with the damaged row is taken for the last")
	}
	rows, _, err = st.FetchTimelineTail("s", 200, true)
	check("the end", rows, err, 1, 2, 3, 4)
	rows, _, _, err = st.FetchProviderSubagentTimeline("s", "sub", 0, 200)
	check("a subagent", rows, err, 1, 2, 3, 4)
	if prompts, err := st.ListTimelinePrompts("s"); err != nil || len(prompts) != 1 || prompts[0].Item.ID != "p1" {
		t.Errorf("prompts = %+v, %v", prompts, err)
	}
	if row, _, err := st.FindTimelineRowByItemID("s", "p2"); err == nil {
		t.Errorf("the damaged row itself was read as %+v", row)
	}
	for _, terms := range [][]string{{"harbour"}, {"harbour", "the"}} {
		hits, _, err := st.SearchText(SearchTextQuery{SessionIDs: []string{"s"}, Terms: terms})
		if err != nil || len(hits) != 4 {
			t.Errorf("search for %q: %+v, %v", terms, hits, err)
		}
	}
}

// One damaged record must leave a bot its other chats, and Kaji Studio its other people and reports.
func TestDamagedChatEmployeeAndReportLeaveTheOthers(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	day := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	for i, id := range []string{"bad", "good"} {
		if err := st.SaveBotChat(BotChat{Address: id, ConnectorID: "conn", At: day}); err != nil {
			t.Fatal(err)
		}
		if err := st.SaveStudioEmployee(protocol.StudioEmployee{ID: id, Room: "engineering", Seat: i + 1}); err != nil {
			t.Fatal(err)
		}
		if err := st.SaveStudioReport(protocol.StudioReport{Period: "morning", At: day.AddDate(0, 0, i)}); err != nil {
			t.Fatal(err)
		}
	}
	for _, where := range []string{"bot_chats SET data = '{' WHERE address = 'bad'", "studio_employees SET data = '{' WHERE id = 'bad'", "studio_reports SET data = '{' WHERE id = '2026-12-01/09'"} {
		if res, err := st.db.Exec("UPDATE " + where); err != nil {
			t.Fatal(err)
		} else if n, _ := res.RowsAffected(); n != 1 {
			t.Fatalf("%s: %d rows", where, n)
		}
	}
	st.cache.clearAll()
	// Twice, as the second reading may come from the cache.
	for range 2 {
		if chats, err := st.ListBotChats("conn", 10); err != nil || len(chats) != 1 || chats[0].Address != "good" {
			t.Errorf("chats = %+v, %v", chats, err)
		}
		if staff, err := st.StudioStaff(); err != nil || len(staff) != 1 || staff[0].ID != "good" {
			t.Errorf("staff = %+v, %v", staff, err)
		}
		if reports, err := st.StudioReports(); err != nil || len(reports) != 1 || !reports[0].At.Equal(day.AddDate(0, 0, 1)) {
			t.Errorf("reports = %+v, %v", reports, err)
		}
	}
}

// The machine of a cloud node may cost money and a credential may still work, so neither is only left out.
func TestDamagedCloudNodeAndCredentialAreNotForgotten(t *testing.T) {
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for _, id := range []string{"bad", "good"} {
		if err := errors.Join(st.SaveCloudNode(CloudNodeRecord{Node: protocol.CloudNode{ID: id}, Image: "ami"}), st.SaveNodeCredential(protocol.NodeCredential{ID: id, Node: "n"})); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.db.Exec(`UPDATE cloud_nodes SET data = '{' WHERE id = 'bad'; UPDATE node_credentials SET data = '{' WHERE id = 'bad'`); err != nil {
		t.Fatal(err)
	}
	st.cache.clearAll()
	for range 2 {
		nodes, err := st.ListCloudNodes()
		if err != nil || len(nodes) != 2 || !nodes[0].Damaged || nodes[0].Node.ID != "bad" || nodes[1].Damaged || nodes[1].Image != "ami" {
			t.Fatalf("nodes = %+v, %v", nodes, err)
		}
		if err := st.SaveCloudNode(nodes[0]); err == nil {
			t.Error("what stands in for a damaged record was saved over it")
		}
		if list, err := st.ListNodeCredentials(); err == nil || !strings.Contains(err.Error(), "bad of a credential") || len(list) != 1 || list[0].ID != "good" {
			t.Errorf("credentials = %+v, %v", list, err)
		}
	}
	var raw string
	if err := st.db.QueryRow(`SELECT data FROM cloud_nodes WHERE id = 'bad'`).Scan(&raw); err != nil || raw != "{" {
		t.Errorf("the damaged record became %q, %v", raw, err)
	}
}

// Somebody whose record is damaged keeps the desk, on every storey.
func TestStudioRosterNamesTheDesksOfDamagedRecords(t *testing.T) {
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for _, e := range []protocol.StudioEmployee{{ID: "a", Room: "design", Seat: 1}, {ID: "b", Room: "design", Level: 2, Upper: true, Seat: 3}, {ID: "c", Room: "design", Seat: 2}} {
		if err := st.SaveStudioEmployee(e); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.db.Exec(`UPDATE studio_employees SET data = '{' WHERE id != 'c'`); err != nil {
		t.Fatal(err)
	}
	staff, unreadable, err := st.StudioRoster()
	if err != nil || len(staff) != 1 || staff[0].ID != "c" {
		t.Fatalf("staff = %+v, %v", staff, err)
	}
	slices.SortFunc(unreadable, func(a, b protocol.StudioEmployee) int { return strings.Compare(a.ID, b.ID) })
	if want := []protocol.StudioEmployee{{ID: "a", Room: "design", Seat: 1}, {ID: "b", Room: "design", Level: 2, Upper: true, Seat: 3}}; !slices.Equal(unreadable, want) {
		t.Errorf("unreadable = %+v, want %+v", unreadable, want)
	}
}
