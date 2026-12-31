package state

import (
	"context"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// GoalDraft is the goal being set or changed in the open dialog. Typed is the composer's text it came from: it leaves the composer once the goal is set.
type GoalDraft struct {
	SessionID, Objective, Typed string
	Check                       string
	MaxTurns, BudgetTokens      int
	Change                      bool
}

// OpenGoalDialog opens the dialog on session sessionID's goal, or on a new one that starts from typed, the composer's text unless that is a command.
func (s *AppState) OpenGoalDialog(sessionID, typed string) {
	a := core.Untracked(s.Scope, func() *protocol.SessionSnapshot { return s.Session(sessionID) })
	if a == nil {
		return
	}
	if g := a.Goal; g != nil {
		s.Shell.GoalDraft.Set(GoalDraft{SessionID: sessionID, Objective: g.Objective, Check: g.Check, MaxTurns: g.MaxTurns, BudgetTokens: g.BudgetTokens, Change: true})
		return
	}
	if strings.HasPrefix(strings.TrimSpace(typed), "/") {
		typed = ""
	}
	s.Shell.GoalDraft.Set(GoalDraft{SessionID: sessionID, Objective: strings.TrimSpace(typed), Typed: typed})
}

// LeaveGoalDialog closes the dialog and leaves the goal as it was.
func (s *AppState) LeaveGoalDialog() { s.Shell.GoalDraft.Set(GoalDraft{}) }

// GoalChecks reports whether a goal of the host's sessions can have a check, which runs a command there (tracked).
func (s *AppState) GoalChecks() bool {
	info := s.ServerInfo.Get()
	return info.Features.GoalChecks && info.Access.Allows(protocol.PermWorkspaceWrite)
}

// SendGoal sets the goal of the open dialog or changes the one it was opened on, which goes on when it had stopped at its limit and has room again. The dialog closes once the host took it; done runs either way.
func (s *AppState) SendGoal(objective, check string, maxTurns, budgetTokens int, done func()) {
	d := s.Shell.GoalDraft.GetUntracked()
	a := core.Untracked(s.Scope, func() *protocol.SessionSnapshot { return s.Session(d.SessionID) })
	cl := s.Client()
	if cl == nil || a == nil {
		done()
		s.NotifyError(locales.DaemonNotConnected(s.Scope))
		return
	}
	call := func(ctx context.Context) (protocol.SessionSnapshot, error) {
		return cl.SetSessionGoal(ctx, protocol.SessionGoalSetRequest{SessionID: d.SessionID, Objective: objective, Check: check, MaxTurns: maxTurns, BudgetTokens: budgetTokens})
	}
	if d.Change {
		req := protocol.SessionGoalUpdateRequest{SessionID: d.SessionID, Objective: &objective, MaxTurns: &maxTurns, BudgetTokens: &budgetTokens}
		if check != d.Check {
			req.Check = &check
		}
		if a.Goal != nil && a.Goal.Status == protocol.GoalBudgetLimited {
			next := *a.Goal
			next.MaxTurns, next.BudgetTokens = maxTurns, budgetTokens
			if !next.Spent() {
				req.Paused = new(bool)
			}
		}
		call = func(ctx context.Context) (protocol.SessionSnapshot, error) { return cl.UpdateSessionGoal(ctx, req) }
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		ag, err := call(ctx)
		s.Scope.Post(func() {
			done()
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			s.upsertSession(ag)
			if s.Shell.GoalDraft.GetUntracked() == d {
				s.LeaveGoalDialog()
			}
			if d.Typed != "" && s.SelectedSessionID.GetUntracked() == d.SessionID && s.ComposerDraft.GetUntracked() == d.Typed {
				s.ComposerDraft.Set("")
			}
		})
	}()
}

// ResumeSessionGoal goes on with a session's goal. One without room for another turn needs a higher limit first, which its dialog asks for.
func (s *AppState) ResumeSessionGoal(sessionID string) {
	if a := core.Untracked(s.Scope, func() *protocol.SessionSnapshot { return s.Session(sessionID) }); a != nil && a.Goal != nil && a.Goal.Spent() {
		s.OpenGoalDialog(sessionID, "")
		return
	}
	s.SetSessionGoalPaused(sessionID, false)
}

// handleGoalCommand runs the /goal composer command on the selected session: alone it opens the dialog, an objective sets the goal, pause and resume control it, and clear (or stop, off, cancel, reset, none) removes it, following Cindy's /goal. A command with attachments is refused and its draft kept.
func (s *AppState) handleGoalCommand(text, args string) {
	sessionID := s.SelectedSessionID.GetUntracked()
	switch {
	case sessionID == "":
		s.ComposerDraft.Set(text)
		s.NotifyError(locales.GoalNeedsSession(s.Scope))
		return
	case len(s.PendingAttachments.GetUntracked()) > 0:
		s.ComposerDraft.Set(text)
		s.NotifyError(locales.GoalNoAttachments(s.Scope))
		return
	case args == "":
		s.OpenGoalDialog(sessionID, "")
		return
	}
	switch strings.ToLower(args) {
	case "pause":
		s.SetSessionGoalPaused(sessionID, true)
	case "resume", "continue":
		s.ResumeSessionGoal(sessionID)
	case "clear", "stop", "off", "cancel", "reset", "none":
		s.ClearSessionGoal(sessionID)
	default:
		draft := s.Chat.SessionDraftKey(sessionID)
		s.sessionGoalCall(func(ctx context.Context, cl *client.Client) (protocol.SessionSnapshot, error) {
			a, err := cl.SetSessionGoal(ctx, protocol.SessionGoalSetRequest{SessionID: sessionID, Objective: args})
			if err != nil {
				s.Scope.Post(func() { s.Chat.RestoreDraft(draft, text, nil) })
			}
			return a, err
		})
	}
}

// SetSessionGoalPaused pauses (true) or resumes (false) a session's goal.
func (s *AppState) SetSessionGoalPaused(sessionID string, paused bool) {
	s.sessionGoalCall(func(ctx context.Context, cl *client.Client) (protocol.SessionSnapshot, error) {
		return cl.UpdateSessionGoal(ctx, protocol.SessionGoalUpdateRequest{SessionID: sessionID, Paused: &paused})
	})
}

// ClearSessionGoal removes a session's goal.
func (s *AppState) ClearSessionGoal(sessionID string) {
	s.sessionGoalCall(func(ctx context.Context, cl *client.Client) (protocol.SessionSnapshot, error) {
		return cl.ClearSessionGoal(ctx, sessionID)
	})
}

// sessionGoalCall runs one goal request off the UI thread and shows the session it returns, or the error.
func (s *AppState) sessionGoalCall(call func(ctx context.Context, cl *client.Client) (protocol.SessionSnapshot, error)) {
	cl := s.askedClient()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		ag, err := call(ctx, cl)
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			s.upsertSession(ag)
		})
	}()
}
