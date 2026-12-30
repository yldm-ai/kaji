package workspace

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// ShowIssueCard opens the board an issue is on.
func ShowIssueCard(cx *core.Scope, app *state.AppState, issue protocol.ForgeIssue) {
	var card protocol.BoardCard
	var ok bool
	cx.Untrack(func() { card, ok = app.Boards.IssueCard(issue) })
	if ok {
		app.Boards.Show(card)
	}
}

// StartIssueLabel names the action that starts work on an issue, and says so when it would be another one beside work that has begun (tracked).
func StartIssueLabel(cx *core.Scope, app *state.AppState, issue protocol.ForgeIssue) string {
	if _, ok := app.IssueWork(issue); ok {
		return locales.GitIssueStartAnother(cx)
	}
	return locales.GitIssueStartWorktree(cx)
}
