//go:build !js

package fixture

import (
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// spacesSeed is a workspace of the Spaces page with the one session it stands for.
type spacesSeed struct {
	id, project, title, branch, provider string
	status                               string // permission, question, failed, limit, ready, working or idle
	add, del                             int
	age                                  time.Duration
	edit                                 func(*protocol.Workspace)
}

var spacesSeeds = []spacesSeed{
	{id: "fix", project: "kaji", title: "fix-auth-401", branch: "fix/auth-401", provider: "claude", status: "permission", add: 84, del: 12, age: 2 * time.Minute, edit: func(w *protocol.Workspace) { w.Pinned = true }},
	{id: "relay", project: "kaji", title: "relay-reconnect", branch: "fix/relay-backoff", provider: "claude", status: "ready", add: 128, del: 41, age: 6 * time.Minute},
	{id: "search", project: "kaji", title: "terminal-search", branch: "feat/terminal-search", provider: "claude", status: "working", add: 302, del: 9},
	{id: "search-ui", project: "kaji", title: "Highlight matches in the scrollback while the search field has the focus", branch: "feat/terminal-search-highlight-scrollback", provider: "codex", status: "working", add: 1024, del: 512, edit: func(w *protocol.Workspace) { w.ParentWorkspaceID = "search" }},
	{id: "search-perf", project: "kaji", title: "search-perf", branch: "perf/search-index", provider: "gemini", status: "limit", age: 40 * time.Minute, edit: func(w *protocol.Workspace) { w.ParentWorkspaceID = "search" }},
	{id: "main", project: "kaji", title: "main", branch: "main", provider: "codex", status: "idle", age: 48 * time.Hour},
	{id: "pages", project: "billing", title: "api-pagination", branch: "feat/cursor-pages", provider: "codex", status: "question", add: 57, del: 3, age: 11 * time.Minute, edit: func(w *protocol.Workspace) { w.LabelIDs = []string{"backend", "customer"} }},
	{id: "invoice", project: "billing", title: "invoice-csv", branch: "feat/invoice-csv", provider: "junie", status: "working", add: 211, edit: func(w *protocol.Workspace) { w.Comment, w.Color = "Finance needs this before the month closes", "sky" }},
	{id: "docs", project: "site", title: "docs-pairing", branch: "docs/pairing", provider: "opencode", status: "ready", add: 46, del: 88, age: time.Hour, edit: func(w *protocol.Workspace) { w.Muted = true }},
	{id: "vite", project: "site", title: "upgrade-vite", branch: "chore/vite", provider: "claude", status: "failed", add: 19, del: 19, age: 3 * time.Hour},
}

// SeedSpaces fills an app with spacesSeeds on a computer named name.
func SeedSpaces(app *nsgotest.App, st *state.AppState, clock func() time.Time, name string) {
	app.Post(func() {
		now := clock()
		var workspaces []protocol.Workspace
		var sessions []protocol.SessionSnapshot
		for _, s := range spacesSeeds {
			at := now.Add(-s.age)
			w := protocol.Workspace{ID: s.id, ProjectID: s.project, Title: s.title, Branch: s.branch, Cwd: "/work/" + s.project, Kind: protocol.WorkspaceKindWorktree, CreatedAt: at, UpdatedAt: at, CheckoutStatus: &protocol.CheckoutStatus{IsGitRepo: true, Branch: s.branch, Additions: s.add, Deletions: s.del}}
			if s.edit != nil {
				s.edit(&w)
			}
			a := protocol.SessionSnapshot{ID: "session-" + s.id, WorkspaceID: s.id, ProjectID: s.project, Provider: s.provider, Title: s.title, Status: protocol.SessionStatusIdle, CreatedAt: at, UpdatedAt: at}
			switch s.status {
			case "permission":
				a.PendingPermissions = []protocol.SessionPermissionRequest{{ID: "p-" + s.id}}
			case "question":
				a.PendingQuestions = []protocol.SessionQuestionRequest{{ID: "q-" + s.id}}
			case "failed":
				a.Status, a.AttentionRequired, a.AttentionReason = protocol.SessionStatusError, true, protocol.AttentionError
			case "limit":
				reset := now.Add(time.Hour)
				a.Status, a.UsageLimit = protocol.SessionStatusError, &protocol.SessionUsageLimit{ResetAt: &reset, AutoResume: true}
			case "ready":
				a.AttentionRequired, a.AttentionReason = true, protocol.AttentionFinished
			case "working":
				a.Status = protocol.SessionStatusRunning
			}
			if a.AttentionRequired {
				a.AttentionTimestamp = &at
			}
			workspaces, sessions = append(workspaces, w), append(sessions, a)
		}
		hosts := st.Hosts.GetUntracked()
		renamed := make([]state.HostEntry, len(hosts))
		copy(renamed, hosts)
		for i := range renamed {
			if renamed[i].ID == st.ActiveHostID.GetUntracked() {
				renamed[i].Name = name
			}
		}
		st.Hosts.Set(renamed)
		st.Labels.Set([]protocol.WorkspaceLabel{{ID: "backend", Name: "backend", Color: "emerald"}, {ID: "customer", Name: "customer request", Color: "orange"}})
		st.Projects.Set([]protocol.Project{{ID: "kaji", Name: "kaji"}, {ID: "billing", Name: "billing-api"}, {ID: "site", Name: "kaji-site"}})
		st.Sessions.Set(sessions)
		st.Workspaces.Set(workspaces)
	})
	app.WaitFor("id:ws-row-fix", 3*time.Second)
	app.Settle()
}

// SetActivities gives the working sessions of the workspaces of SeedSpaces something to do, for three minutes now.
func SetActivities(app *nsgotest.App, st *state.AppState, clock func() time.Time, kinds map[string]protocol.ActivityKind) {
	app.Post(func() {
		since := clock().Add(-3*time.Minute - 10*time.Second)
		sessions := slices.Clone(st.Sessions.GetUntracked())
		for i := range sessions {
			if kind, ok := kinds[sessions[i].WorkspaceID]; ok {
				sessions[i].Status, sessions[i].Activity, sessions[i].TurnStartedAt, sessions[i].QuietSince = protocol.SessionStatusRunning, kind, &since, nil
				if kind == protocol.ActivityQuiet {
					// A daemon says this with the time and not as an activity.
					sessions[i].Activity, sessions[i].QuietSince = "", &since
				}
			}
		}
		st.Sessions.Set(sessions)
	})
	app.Settle()
}
