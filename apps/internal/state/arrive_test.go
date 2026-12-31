//go:build !js && !ios && !android

package state

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// What the user asked for opens by itself only while they are where they asked for it. Elsewhere a notice offers it, and the next computer gets nothing of it.
func TestWhatIsMadeWaitsToBeOpened(t *testing.T) {
	pr := protocol.PullRequestInfo{Number: 7, Title: "Fix login"}
	made := protocol.CreateWorkspaceResponse{Workspace: protocol.Workspace{ID: "pr-7", Cwd: "/pr-7", Title: "#7 Fix login"}}
	for name, c := range map[string]struct {
		kind   string
		answer any
		ask    func(*AppState)
		// called is what the notice says, and opens what shows once it was pressed.
		called string
		opens  func(*AppState) bool
	}{
		"a pull request": {protocol.MsgCreateWorkspaceReq, made, func(s *AppState) { s.StartWorkspaceFromPR(pr) }, "Created #7 Fix login",
			func(s *AppState) bool { return s.SelectedWorkspaceID.GetUntracked() == "pr-7" }},
		"a bot": {protocol.MsgBotCreateReq, protocol.Bot{ID: "docs", Name: "Docs"}, func(s *AppState) { s.Bots.CreateBot(protocol.BotCreateRequest{Name: "Docs"}, nil) }, "Created Docs",
			func(s *AppState) bool { return s.Bots.SelectedBotID.GetUntracked() == "docs" }},
		"a group": {protocol.MsgBotGroupUpsertReq, protocol.BotGroup{ID: "team", Name: "Team"}, func(s *AppState) { s.Bots.CreateGroup(protocol.BotGroup{Name: "Team"}, func() {}) }, "Created Team",
			func(s *AppState) bool { return s.Bots.SelectedGroupID.GetUntracked() == "team" }},
	} {
		t.Run(name, func(t *testing.T) {
			app, s, d := startSurfaceApp(t)
			d.reply(c.kind, c.answer)
			s.SelectWorkspace("a")
			app.Settle()
			answerAfter(app, d, c.kind, func() { c.ask(s) }, func() { s.SelectWorkspace("b") })
			if c.opens(s) || s.SelectedWorkspaceID.GetUntracked() != "b" {
				t.Fatal("it takes the user away from where they went")
			}
			app.WaitFor("text:"+c.called, 5*time.Second)
			app.Press("text:Open")
			app.WaitUntil(5*time.Second, func() bool { return c.opens(s) })

			s.Toasts.DismissAll()
			s.Bots.SelectedBotID.Set("")
			s.Bots.SelectedGroupID.Set("")
			s.SelectWorkspace("a")
			answerAfter(app, d, c.kind, func() { c.ask(s) }, func() {
				s.swapHostLists("other")
				s.ActiveHostID.Set("other")
				s.Workspaces.Set(nil)
				s.Bots.Bots.Set(nil)
				s.Bots.Groups.Set(nil)
			})
			if c.opens(s) || len(s.Workspaces.GetUntracked())+len(s.Bots.Bots.GetUntracked())+len(s.Bots.Groups.GetUntracked()) != 0 {
				t.Error("the next computer shows what the first one made")
			}
			app.WaitFor("text:"+c.called, 5*time.Second)
		})
	}
}
