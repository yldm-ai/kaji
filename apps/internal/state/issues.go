package state

import (
	"context"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// RefreshForgeIssues fetches open GitHub issues for the active workspace via gh CLI.
func (s *AppState) RefreshForgeIssues(cwd string) {
	cl := s.Client()
	if cl == nil || cwd == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		issues, err := cl.ListForgeIssues(ctx, cwd, "open", 20)
		s.Scope.Post(func() {
			// The issues of a checkout that is no longer the open one are not shown under the next.
			if ws := s.GitWorkspace(); ws == nil || ws.Cwd != cwd {
				return
			}
			if err != nil {
				issues = nil
			}
			s.ForgeIssues.Set(issues)
		})
	}()
}

// RefreshLinearIssues fetches the host's Linear task feed for the unified task drawer.
func (s *AppState) RefreshLinearIssues() {
	cl := s.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		issues, err := cl.ListLinearIssues(ctx, "open", 30)
		if err != nil {
			s.Scope.Post(func() { s.LinearIssues.Set(nil) })
			return
		}
		s.Scope.Post(func() { s.LinearIssues.Set(issues) })
	}()
}

// RefreshJiraIssues fetches Jira tasks for the unified task drawer.
func (s *AppState) RefreshJiraIssues() {
	cl := s.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		issues, err := cl.ListJiraIssues(ctx, "open", 30)
		if err != nil {
			s.Scope.Post(func() { s.JiraIssues.Set(nil) })
			return
		}
		s.Scope.Post(func() { s.JiraIssues.Set(issues) })
	}()
}

// Task drawer sources (AppState.TaskDrawer): the checkout's forge, Linear and Jira.
const (
	TaskSourceForge  = "github"
	TaskSourceLinear = "linear"
	TaskSourceJira   = "jira"
)

// OpenTaskDrawer lists source's open issues in the PR pane's task drawer, loading them afresh, and shows the PR pane.
func (s *AppState) OpenTaskDrawer(source string) {
	switch source {
	case TaskSourceLinear:
		s.RefreshLinearIssues()
	case TaskSourceJira:
		s.RefreshJiraIssues()
	default:
		if ws := s.GitWorkspace(); ws != nil {
			s.RefreshForgeIssues(ws.Cwd)
		}
	}
	if ws := core.Untracked(s.Scope, s.SelectedWorkspace); ws != nil && core.Untracked(s.Scope, s.Boards.TakesIssues) {
		// The list says which of the issues are on a board already.
		s.Boards.Load(ws.ProjectID)
	}
	s.TaskDrawer.Set(source)
	s.ActiveNav.Set(NavWorkspace)
	s.ShowPane(PaneGit)
}

// StartWorkspaceFromIssue creates an isolated worktree and a session briefed on an issue; the daemon renders the repository's issue prompt and derives the branch and title.
func (s *AppState) StartWorkspaceFromIssue(issue protocol.ForgeIssue) {
	ws := s.GitWorkspace()
	if ws == nil {
		return
	}
	baseCwd := ws.Cwd
	if ws.OriginalWorkDir != "" {
		baseCwd = ws.OriginalWorkDir
	}
	profileID := ""
	if s.SelectedSessionID.GetUntracked() == "" {
		profileID = s.SelectedProfileID.GetUntracked()
	}
	s.CreateWorkspace(protocol.CreateWorkspaceRequest{
		ProjectID:      ws.ProjectID,
		Cwd:            baseCwd,
		CreateWorktree: true,
		BaseBranch:     ws.BaseBranch,
		InitialSession: &protocol.SessionConfig{
			ProfileID:       profileID,
			Provider:        s.ComposerProvider.GetUntracked(),
			Model:           s.ComposerModel.GetUntracked(),
			Mode:            s.ComposerMode.GetUntracked(),
			ThinkingOption:  s.ComposerThinking.GetUntracked(),
			ProviderOptions: s.ComposerOptions.GetUntracked(),
		},
		Issue: &issue,
	})
}
