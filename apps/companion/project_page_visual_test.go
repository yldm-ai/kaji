package main

import (
	"fmt"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone/navigation"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone/shell"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestProjectPageWithManySessions opens a busy project, whose sessions are on two computers that answer and one that is away, and one that nobody works in yet.
func TestProjectPageWithManySessions(t *testing.T) {
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{SkipFirstRun: true, InitialAppearance: "light"})
		return shell.Root{Client: client, App: st}
	},
		nsgotest.Size(390, 844),
		nsgotest.Idiom(core.IdiomPhone),
		nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"zh-Hans"}`}),
	)
	const wait = 15 * time.Second
	app.Settle()
	app.Post(st.StartDemo)
	app.WaitFor("id:team-show-projects", wait)
	app.Press("id:team-show-projects")
	app.WaitFor("id:team-projects", wait)
	const repo = "https://github.com/acme/atlas.git"
	project := protocol.Project{ID: "atlas", Name: "atlas", Path: "/Users/demo/src/atlas", RemoteURL: repo}
	titles := []string{"手机端会话列表按运行、等待和完成分组，并显示所在电脑", "修复支付回调在网络抖动时重复入账的问题，并补上回归测试", "升级构建工具链", "把设置页的语言切换改成立即生效，不再需要重新启动应用"}
	now := time.Now()
	make1 := func(host string, n int, change func(i int, a *protocol.SessionSnapshot)) ([]protocol.Workspace, []protocol.SessionSnapshot) {
		var ws []protocol.Workspace
		var ss []protocol.SessionSnapshot
		for i := range n {
			id := fmt.Sprintf("%s-%02d", host, i)
			a := protocol.SessionSnapshot{ID: "se-" + id, WorkspaceID: "ws-" + id, Title: titles[i%len(titles)], Provider: []string{"claude", "codex"}[i%2], Status: protocol.SessionStatusIdle, LastSequence: 1, UpdatedAt: now.Add(-time.Duration(i*17+3) * time.Minute)}
			change(i, &a)
			ws = append(ws, protocol.Workspace{ID: a.WorkspaceID, Title: a.Title, ProjectID: "atlas", UpdatedAt: a.UpdatedAt})
			ss = append(ss, a)
		}
		return ws, ss
	}
	runs := func(a *protocol.SessionSnapshot) {
		a.Status, a.ActiveTurnID = protocol.SessionStatusRunning, "turn"
	}
	asks := func(a *protocol.SessionSnapshot) {
		a.PendingPermissions = []protocol.SessionPermissionRequest{{ID: "ask-" + a.ID, SessionID: a.ID, ToolName: "Bash", Command: "git push", CreatedAt: a.UpdatedAt}}
	}
	ownWS, own := make1("here", 18, func(i int, a *protocol.SessionSnapshot) {
		switch i {
		case 4, 9:
			runs(a)
		case 6:
			asks(a)
		case 12:
			a.Status, a.LastError = protocol.SessionStatusError, "exit 1"
		}
	})
	studioWS, studio := make1("studio", 7, func(i int, a *protocol.SessionSnapshot) {
		if i == 1 {
			runs(a)
		}
	})
	awayWS, away := make1("away", 3, func(int, *protocol.SessionSnapshot) {})
	app.Post(func() {
		st.Projects.Set(append([]protocol.Project{project, {ID: "new", Name: "new-project", Path: "/Users/demo/src/new"}}, st.Projects.GetUntracked()...))
		st.Workspaces.Set(append(ownWS, st.Workspaces.GetUntracked()...))
		st.Sessions.Set(append(own, st.Sessions.GetUntracked()...))
		st.RemoteSessions.Set(map[string]state.RemoteHost{
			"studio": {ID: "studio", Name: "Mac Studio", ServerID: "srv-studio", Status: state.RemoteOnline, Projects: []protocol.Project{project}, Workspaces: studioWS, Sessions: studio},
			"away":   {ID: "away", Name: "build-linux", ServerID: "srv-away", Status: state.RemoteOffline, Projects: []protocol.Project{project}, Workspaces: awayWS, Sessions: away},
		})
	})
	open := func(id string) {
		app.Post(func() { navigation.Of(st.Shell).OpenPhoneDetail(navigation.PhoneTeamDetail, "project:"+id) })
		app.WaitFor("id:team-project-detail-"+id, wait)
		app.Settle()
	}
	open("atlas")
	app.Screenshot("phone/project-busy")
	app.Post(func() { _ = st.AppearancePref.Set("dark") })
	app.Settle()
	app.Screenshot("phone/project-busy-dark")
	app.ScrollIntoView("id:team-project-more-done")
	app.Settle()
	app.Screenshot("phone/project-folded")
	app.Press("id:team-project-more-done")
	app.WaitForGone("id:team-project-more-done", wait)
	app.Post(func() { _ = st.AppearancePref.Set("light"); navigation.Of(st.Shell).MobileBack() })
	app.WaitForGone("id:team-project-detail-atlas", wait)
	open("new")
	app.Screenshot("phone/project-empty")
	app.Post(func() { navigation.Of(st.Shell).MobileBack() })
	app.WaitForGone("id:team-project-detail-new", wait)
	open("calendar")
	app.Screenshot("phone/project-calendar")
	var first state.SessionEntry
	app.Post(func() {
		first = core.Untracked(st.Scope, func() state.SessionEntry { return st.ProjectSessions("calendar")[0] })
	})
	app.Settle()
	app.Press("id:team-project-session-" + first.ID)
	app.WaitForGone("id:team-project-list", wait)
	app.Settle()
	app.Screenshot("phone/project-session-open")
}
