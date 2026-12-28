package state

import (
	"context"
	"time"

	"github.com/nsgo-dev/nsgo/core"
)

// GitGuide says how to install git on each system.
const GitGuide = "https://git-scm.com/downloads"

// GitMissing reports whether the open workspace's computer has no git (tracked).
func (s *AppState) GitMissing() bool {
	st := s.CheckoutStatus.Get()
	return st != nil && st.GitMissing
}

// watchForGit looks again whether the open workspace and the project on Home have git, when one is opened and when the user comes back to the window: git is installed in another one. The daemon corrects what it knows of the project by itself.
func (s *AppState) watchForGit(cx *core.Scope) {
	cx.Effect(func() {
		if cx.Env().Lifecycle() != core.LifecycleActive || s.ConnStatus.Get() != "connected" {
			return
		}
		cx.Untrack(func() {
			if ws := s.SelectedWorkspace(); ws != nil && s.GitMissing() {
				s.refreshWorkspaceSurface(ws.ID, ws.Cwd, ws.BaseBranch)
			}
		})
	})
	cx.Effect(func() {
		if cx.Env().Lifecycle() != core.LifecycleActive || s.ConnStatus.Get() != "connected" || (!s.HomeShown() && !s.Shell.OnboardingOpen.Get()) {
			return
		}
		p := s.Home.Project()
		if _, away := s.Home.Elsewhere(); p == nil || p.IsGitRepo || away {
			s.Home.GitMissing.Set(false)
			return
		}
		s.lookForGitOn(p.ID, p.Path)
	})
}

// lookForGitOn asks the computer of Home's project, id at path, whether it has git.
func (s *AppState) lookForGitOn(id, path string) {
	cl := s.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		st, err := cl.CheckoutStatus(ctx, path, "")
		s.Scope.Post(func() {
			if cur := core.Untracked(s.Scope, s.Home.Project); err == nil && s.Client() == cl && cur != nil && cur.ID == id {
				s.Home.GitMissing.Set(st.GitMissing)
			}
		})
	}()
}
