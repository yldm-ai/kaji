//go:build !js

package state

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func seedPullsBench(b *testing.B, nPRs int) (*core.Scope, *AppState) {
	b.Helper()
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	b.Cleanup(cx.Dispose)
	app := NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
	now := cx.Now()
	yes, no := true, false
	items := make([]PullRequest, nPRs)
	statuses := []string{"CLEAN", "DIRTY", "BLOCKED", "BEHIND", "UNSTABLE", "mergeable", "conflict", "UNKNOWN"}
	for i := range nPRs {
		repo := fmt.Sprintf("acme/service-%02d", i%20)
		var mergeable *bool
		if i%3 == 0 {
			mergeable = &yes
		} else if i%3 == 1 {
			mergeable = &no
		}
		var checks []protocol.CICheck
		if i%4 == 0 {
			checks = []protocol.CICheck{
				{Name: "unit", Status: "completed", Conclusion: "success"},
				{Name: "lint", Status: "completed", Conclusion: "failure"},
			}
		} else if i%4 == 1 {
			checks = []protocol.CICheck{
				{Name: "unit", Status: "completed", Conclusion: "success"},
			}
		}
		age := time.Duration(i) * time.Hour
		if i%7 == 0 {
			age = 14 * 24 * time.Hour
		}
		items[i] = PullRequest{
			ProjectID:  fmt.Sprintf("proj-%02d", i%20),
			Cwd:        fmt.Sprintf("/repos/service-%02d", i%20),
			Repository: repo,
			Info: protocol.PullRequestInfo{
				Number:           100 + i,
				Title:            fmt.Sprintf("Optimize client pipeline stage %d for module %d", i, i%15),
				State:            "open",
				URL:              fmt.Sprintf("https://github.com/%s/pull/%d", repo, 100+i),
				Author:           fmt.Sprintf("dev-%02d", i%12),
				HeadBranch:       fmt.Sprintf("perf/stage-%03d", i),
				Mergeable:        mergeable,
				MergeStateStatus: statuses[i%len(statuses)],
				Checks:           checks,
				UpdatedAt:        now.Add(-age),
			},
		}
	}
	app.Pulls.Items.Set(items)
	return cx, app
}

func BenchmarkPullsShown_200PRs(b *testing.B) {
	_, app := seedPullsBench(b, 200)
	app.Pulls.Query.Set("optimize stage")
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		got := app.Pulls.Shown()
		if len(got) == 0 {
			b.Fatal("expected matches")
		}
	}
}

func BenchmarkPullsCountsAndRepos_200PRs(b *testing.B) {
	_, app := seedPullsBench(b, 200)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		all := app.Pulls.Count(PullsAll)
		mergeable := app.Pulls.Count(PullsMergeable)
		conflict := app.Pulls.Count(PullsConflict)
		stale := app.Pulls.Count(PullsStale)
		repos := app.Pulls.Repositories()
		if all != 200 || mergeable < 0 || conflict == 0 || stale == 0 || len(repos) != 20 {
			b.Fatalf("unexpected counts: all=%d mergeable=%d conflict=%d stale=%d repos=%d", all, mergeable, conflict, stale, len(repos))
		}
	}
}

func BenchmarkPullsSessions_500Sessions(b *testing.B) {
	_, app := seedPullsBench(b, 10)
	const targetURL = "https://github.com/acme/service-00/pull/100"
	sessions := make([]protocol.SessionSnapshot, 500)
	refs := make(map[string][]protocol.SessionPRRef, 40)
	for i := range 500 {
		id := fmt.Sprintf("se-%04d", i)
		sessions[i] = protocol.SessionSnapshot{ID: id, Title: fmt.Sprintf("Session %d", i)}
		if i%25 == 0 {
			refs[id] = []protocol.SessionPRRef{{URL: fmt.Sprintf("https://github.com/acme/service-%02d/pull/%d", i%20, 100+i%10), Origin: protocol.SessionPRRefCreated}}
		}
	}
	refs["se-0100"] = []protocol.SessionPRRef{{URL: targetURL, Origin: protocol.SessionPRRefCreated}}
	refs["se-0250"] = []protocol.SessionPRRef{{URL: targetURL, Origin: "mentioned"}}
	app.Sessions.Set(sessions)
	app.SessionPRRefs.Set(refs)
	pr := app.Pulls.Items.GetUntracked()[0]
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		got := app.Pulls.Sessions(pr)
		if len(got) < 2 {
			b.Fatalf("got %d sessions", len(got))
		}
	}
}

func BenchmarkBuildWorkspaceTopicSections_200WS(b *testing.B) {
	topics := []string{"", "Payments", "releases", "Auth", "infra", "Docs", "mobile", "Perf", "Billing", "UI", "Search", "Sync", "Agents", "Boards", "Deploy", "Metrics", "Tests", "Security", "API", "CLI"}
	workspaces := make([]protocol.Workspace, 200)
	for i := range workspaces {
		workspaces[i] = protocol.Workspace{
			ID:    fmt.Sprintf("ws-%04d", i),
			Title: fmt.Sprintf("Workspace %d", i),
			Topic: topics[i%len(topics)],
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		secs := BuildWorkspaceTopicSections(workspaces)
		names := topicNames(workspaces)
		if len(secs) != len(topics) || len(names) != len(topics)-1 {
			b.Fatalf("got %d secs, %d names", len(secs), len(names))
		}
	}
}

func BenchmarkSessionRefCandidates_500Sessions(b *testing.B) {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	b.Cleanup(cx.Dispose)
	app := NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
	now := time.Now()
	workspaces := make([]protocol.Workspace, 200)
	for i := range workspaces {
		workspaces[i] = protocol.Workspace{ID: fmt.Sprintf("ws-%03d", i), Title: fmt.Sprintf("Feature Auth Module %d", i)}
	}
	sessions := make([]protocol.SessionSnapshot, 500)
	for i := range sessions {
		sessions[i] = protocol.SessionSnapshot{
			ID:          fmt.Sprintf("se-%04d", i),
			WorkspaceID: workspaces[i%len(workspaces)].ID,
			Title:       fmt.Sprintf("Investigate auth flow %d", i),
			Archived:    i%3 == 0,
			UpdatedAt:   now.Add(-time.Duration(i) * time.Minute),
		}
	}
	app.Workspaces.Set(workspaces)
	app.Sessions.Set(sessions)
	app.SelectedSessionID.Set("se-0000")
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		got := app.SessionRefCandidates("auth")
		if len(got) != sessionRefCandidatesMax {
			b.Fatalf("got %d candidates", len(got))
		}
	}
}

func BenchmarkDraftEditKeystroke_NoMentions(b *testing.B) {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	b.Cleanup(cx.Dispose)
	app := NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
	prev := "Please profile the rendering loop and check whether the sidebar re-renders unnecessarily when a background session receives status updates from the daemon."
	next := prev + " Also verify tests."
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		s := app.rewriteSessionLinks(prev, next)
		s = app.Prompts.takeMention(s)
		app.attachMentionedSessions(s)
		if s != next {
			b.Fatal("unexpected rewrite")
		}
	}
}

func BenchmarkPromptsCandidatesAndRecent_100Prompts(b *testing.B) {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	b.Cleanup(cx.Dispose)
	app := NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
	now := time.Now()
	body := strings.Repeat("Inspect every changed file and verify invariants.\n", 20)
	list := make([]protocol.SavedPrompt, 100)
	for i := range list {
		scope := protocol.PromptScopeDaemon
		if i%4 == 0 {
			scope = protocol.PromptScopeBuiltin
		}
		list[i] = protocol.SavedPrompt{
			Name:      fmt.Sprintf("prompt-%03d", i),
			Title:     fmt.Sprintf("Code Review Checklist %d", i),
			Body:      body,
			Scope:     scope,
			UpdatedAt: now.Add(-time.Duration(i) * time.Hour),
		}
	}
	app.Prompts.List.Set(list)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		cands := app.Prompts.Candidates("review")
		rec := app.Prompts.Recent(6)
		if len(cands) != 100 || len(rec) != 6 {
			b.Fatalf("got %d cands, %d recent", len(cands), len(rec))
		}
	}
}

func BenchmarkSanitizeLinkedPrompt(b *testing.B) {
	clean := strings.Repeat("Review the pull request and check allocation budgets across the UI layer. ", 6)
	dirty := "  Hello\r\n\u200Bworld\u200Dtest\uFEFF line 2\u2028👨‍👩‍👧‍👦 ok\u200C " + clean
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		t1, h1 := SanitizeLinkedPrompt(clean)
		t2, h2 := SanitizeLinkedPrompt(dirty)
		if t1 == "" || h1 != 0 || t2 == "" || h2 != 4 {
			b.Fatalf("unexpected: h1=%d h2=%d", h1, h2)
		}
	}
}

func BenchmarkParseRepoRef(b *testing.B) {
	inputs := []string{
		"yldm-ai/kaji",
		"https://github.com/yldm-ai/kaji/pull/1755",
		"git@github.com:yldm-ai/kaji.git",
		"https://gitlab.example.com/team/sub-repo.git",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		got, ok := ParseRepoRef(inputs[i%len(inputs)])
		if !ok || got == "" {
			b.Fatalf("failed on %q", inputs[i%len(inputs)])
		}
	}
}

func BenchmarkProjectMentions_100Projects(b *testing.B) {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	b.Cleanup(cx.Dispose)
	app := NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
	projects := make([]protocol.Project, 100)
	for i := range projects {
		name := fmt.Sprintf("Project-%03d", 99-i)
		if i%2 == 0 {
			name = strings.ToLower(name)
		}
		projects[i] = protocol.Project{ID: fmt.Sprintf("p-%03d", i), Name: name, Path: fmt.Sprintf("/repos/%s", name)}
	}
	app.Projects.Set(projects)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		got := app.ProjectMentions()
		if len(got) != 100 {
			b.Fatalf("got %d projects", len(got))
		}
	}
}

func BenchmarkShareSessions_500Sessions(b *testing.B) {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	b.Cleanup(cx.Dispose)
	app := NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
	now := time.Now()
	workspaces := make([]protocol.Workspace, 200)
	for i := range workspaces {
		workspaces[i] = protocol.Workspace{ID: fmt.Sprintf("ws-%03d", i), Title: fmt.Sprintf("Workspace Fix %d", i)}
	}
	sessions := make([]protocol.SessionSnapshot, 500)
	for i := range sessions {
		sessions[i] = protocol.SessionSnapshot{
			ID:                fmt.Sprintf("se-%04d", i),
			WorkspaceID:       workspaces[i%len(workspaces)].ID,
			Title:             fmt.Sprintf("Fix issue %d in client", i),
			AttentionRequired: i%11 == 0,
			UpdatedAt:         now.Add(-time.Duration(i) * time.Minute),
		}
	}
	app.Workspaces.Set(workspaces)
	app.Sessions.Set(sessions)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		got := app.Shares.ShareSessions("fix")
		if len(got) != 500 {
			b.Fatalf("got %d sessions", len(got))
		}
	}
}

func BenchmarkConversationPictures_500Rows(b *testing.B) {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	b.Cleanup(cx.Dispose)
	app := NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
	rows := make([]protocol.TimelineRow, 500)
	for i := range rows {
		switch i % 10 {
		case 0:
			rows[i] = protocol.TimelineRow{
				SessionID: "se-1", Sequence: int64(i + 1),
				Item: protocol.TimelineItem{
					Type: protocol.TimelineUserMessage,
					Attachments: []protocol.SessionAttachment{
						{Type: "file", MimeType: "Image/PNG", Path: fmt.Sprintf("shots/s-%02d.png", i%25), Name: "shot.png"},
					},
				},
			}
		case 5:
			rows[i] = protocol.TimelineRow{
				SessionID: "se-1", Sequence: int64(i + 1),
				Item: protocol.TimelineItem{
					Type: protocol.TimelineAssistantMessage,
					Text: fmt.Sprintf("See ![fig-%d](assets/fig-%02d.png) for details.", i, i%25),
				},
			}
		default:
			rows[i] = protocol.TimelineRow{
				SessionID: "se-1", Sequence: int64(i + 1),
				Item: protocol.TimelineItem{
					Type: protocol.TimelineAssistantMessage,
					Text: "Checked the implementation and verified all tests pass cleanly.",
				},
			}
		}
	}
	app.TimelineSignal("se-1").Set(rows)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		pics := app.conversationPictures("se-1")
		if len(pics) == 0 {
			b.Fatal("expected pictures")
		}
	}
}

func BenchmarkMcpTargetAndFillInputs(b *testing.B) {
	cfg := protocol.McpServerConfig{
		Type:    "stdio",
		Command: "npx",
		Args:    []string{"-y", "@modelcontextprotocol/server-filesystem", "--root={workspace}", "--token={api_token}", "--region={region}", "--mode=strict"},
		Env: map[string]string{
			"API_TOKEN": "{api_token}",
			"REGION":    "{region}",
			"OPT_FLAG":  "{optional_flag}",
			"STATIC":    "enabled",
		},
		Headers: map[string]string{
			"Authorization": "Bearer {api_token}",
			"X-Tenant":      "{tenant}",
		},
	}
	inputs := []protocol.McpDirectoryInput{
		{Name: "workspace", Required: true},
		{Name: "api_token", Required: true, Secret: true},
		{Name: "region", Required: true},
		{Name: "tenant", Required: true},
		{Name: "optional_flag", Required: false},
	}
	values := map[string]string{
		"workspace": "/repo/kaji",
		"api_token": "${MCP_TOKEN}",
		"region":    "us-east-1",
		"tenant":    "acme",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		t := McpTarget(cfg)
		out, err := fillMcpInputs(cfg, inputs, values)
		if err != nil || t == "" || len(out.Args) != len(cfg.Args) {
			b.Fatalf("unexpected: err=%v t=%q", err, t)
		}
	}
}

func TestPass20SanitizeLinkedPromptParity(t *testing.T) {
	cases := []struct {
		raw        string
		wantText   string
		wantHidden int
	}{
		{"  plain ASCII prompt\twith\nnewline  ", "plain ASCII prompt\twith\nnewline", 0},
		{"a\r\nb\rc\u2028d\u2029e", "a\nb\nc\nd\ne", 0},
		{"hi\u200B\u200C\uFEFFthere", "hithere", 3},
		{"\u200Dstart", "start", 1},
		{"end\u200D", "end", 1},
		{"a\u200Db", "ab", 1},
		{"👨\u200D👩\u200D👧", "👨\u200D👩\u200D👧", 0},
		// Hidden character between emoji and ZWJ is removed before ZWJ check, leaving emoji adjacent to ZWJ.
		{"👨\u200B\u200D👩", "👨\u200D👩", 1},
		{"\x00\x07\x7f\u0080\u00AD\U000E0001ok", "ok", 6},
	}
	for _, tc := range cases {
		got, hidden := SanitizeLinkedPrompt(tc.raw)
		if got != tc.wantText || hidden != tc.wantHidden {
			t.Errorf("SanitizeLinkedPrompt(%q) = (%q, %d), want (%q, %d)", tc.raw, got, hidden, tc.wantText, tc.wantHidden)
		}
	}
}

func TestPass20ParseRepoRefParity(t *testing.T) {
	cases := []struct {
		in     string
		want   string
		wantOK bool
	}{
		{"yldm-ai/kaji", "yldm-ai/kaji", true},
		{"yldm-ai/kaji/extra", "", false},
		{"https://github.com/yldm-ai/kaji/pull/12", "yldm-ai/kaji", true},
		{"git@github.com:yldm-ai/kaji.git", "yldm-ai/kaji", true},
		{"-bad/kaji", "", false},
		{"owner/", "", false},
		{"", "", false},
	}
	for _, tc := range cases {
		got, ok := ParseRepoRef(tc.in)
		if got != tc.want || ok != tc.wantOK {
			t.Errorf("ParseRepoRef(%q) = (%q, %v), want (%q, %v)", tc.in, got, ok, tc.want, tc.wantOK)
		}
	}
}

