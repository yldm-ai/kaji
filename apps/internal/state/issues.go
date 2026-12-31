package state

import (
	"context"
	"maps"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// IssueRead is how the last read of a source's open issues stands.
type IssueRead struct {
	Reading bool
	// Err says why the issues could not be read, "" when they were.
	Err string
	// number tells this read from the ones before it, whose answers no longer count.
	number int
}

// IssueRead returns how reading the issues of source, one of the task drawer's, stands (tracked).
func (s *AppState) IssueRead(source string) IssueRead { return s.issueReads.Get()[source] }

// readIssues reads the open issues of source into list. An answer counts only while no later read was asked for and the issues have not been forgotten.
func (s *AppState) readIssues(source string, list *core.Signal[[]protocol.ForgeIssue], read func(context.Context, *client.Client) ([]protocol.ForgeIssue, error)) {
	s.issueReadCount++
	number := s.issueReadCount
	set := func(r IssueRead) {
		r.number = number
		next := map[string]IssueRead{}
		maps.Copy(next, s.issueReads.GetUntracked())
		next[source] = r
		s.issueReads.Set(next)
	}
	cl := s.Client()
	if cl == nil {
		list.Set(nil)
		set(IssueRead{Err: locales.DaemonNotConnected(s.Scope)})
		return
	}
	set(IssueRead{Reading: true})
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		issues, err := read(ctx, cl)
		s.Scope.Post(func() {
			if s.issueReads.GetUntracked()[source].number != number {
				return
			}
			if err != nil {
				list.Set(nil)
				set(IssueRead{Err: s.UserError(err)})
				return
			}
			list.Set(issues)
			set(IssueRead{})
		})
	}()
}

// forgetIssues drops the issues of source, whose checkout or host is left, and closes the task drawer that lists them.
func (s *AppState) forgetIssues(source string) {
	list := s.ForgeIssues
	switch source {
	case TaskSourceLinear:
		list = s.LinearIssues
	case TaskSourceJira:
		list = s.JiraIssues
	}
	if len(list.GetUntracked()) > 0 {
		list.Set(nil)
	}
	if _, ok := s.issueReads.GetUntracked()[source]; ok {
		next := maps.Clone(s.issueReads.GetUntracked())
		delete(next, source)
		s.issueReads.Set(next)
	}
	if s.TaskDrawer.GetUntracked() == source {
		s.TaskDrawer.Set("")
	}
}

// RefreshForgeIssues reads the open issues of the checkout in cwd from its forge.
func (s *AppState) RefreshForgeIssues(cwd string) {
	if cwd == "" {
		return
	}
	s.readIssues(TaskSourceForge, s.ForgeIssues, func(ctx context.Context, cl *client.Client) ([]protocol.ForgeIssue, error) {
		return cl.ListForgeIssues(ctx, cwd, "open", 20)
	})
}

// RefreshLinearIssues reads the open issues of the host's Linear account.
func (s *AppState) RefreshLinearIssues() {
	s.readIssues(TaskSourceLinear, s.LinearIssues, func(ctx context.Context, cl *client.Client) ([]protocol.ForgeIssue, error) {
		return cl.ListLinearIssues(ctx, "open", 30)
	})
}

// RefreshJiraIssues reads the open issues of the host's Jira account.
func (s *AppState) RefreshJiraIssues() {
	s.readIssues(TaskSourceJira, s.JiraIssues, func(ctx context.Context, cl *client.Client) ([]protocol.ForgeIssue, error) {
		return cl.ListJiraIssues(ctx, "open", 30)
	})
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

// IssueWork returns the workspace that was started from issue and is not archived, on the active host or, with a HostID, on another one (tracked).
func (s *AppState) IssueWork(issue protocol.ForgeIssue) (HostWorkspace, bool) {
	if ws, ok := protocol.WorkspaceOfIssue(s.Workspaces.Get(), issue); ok {
		return HostWorkspace{Workspace: ws}, true
	}
	ref := protocol.BoardCardIssueOf(issue)
	for _, hw := range s.RemoteWorkspaces.Get() {
		if w := hw.Workspace; !w.Archived && w.Issue != nil && w.Issue.Same(ref) {
			return hw, true
		}
	}
	return HostWorkspace{}, false
}

// OpenIssueWork opens the workspace that works on issue.
func (s *AppState) OpenIssueWork(issue protocol.ForgeIssue) {
	var hw HostWorkspace
	var ok bool
	s.Scope.Untrack(func() { hw, ok = s.IssueWork(issue) })
	switch {
	case !ok:
	case hw.HostID != "":
		s.OpenHostWorkspace(hw)
	default:
		s.SelectWorkspace(hw.Workspace.ID)
	}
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
