package workspace

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/workspace"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// issueBoardAction puts an issue on the project's board, and opens the board for one that is there.
func issueBoardAction(cx *core.Scope, app *state.AppState, issue func() protocol.ForgeIssue) core.Node {
	id := workspace.NonEmptyIssueID(core.Untracked(cx, issue))
	return core.Show{When: app.Boards.TakesIssues, Then: func(cx *core.Scope) core.Node {
		return core.Show{
			When: func() bool { _, ok := app.Boards.IssueCard(issue()); return ok },
			Then: func(cx *core.Scope) core.Node {
				return motion.Action{TestID: "btn-issue-on-board-" + id, TextFunc: func() string { return locales.GitIssueOnBoard(cx) }, Icon: lucide.Check, Variant: ui.ButtonGhost, Size: ui.SizeSmall, OnPress: func() { workspace.ShowIssueCard(cx, app, core.Untracked(cx, issue)) }}
			},
			Else: func(cx *core.Scope) core.Node {
				return motion.Action{TestID: "btn-issue-to-board-" + id, TextFunc: func() string { return locales.GitIssueToBoard(cx) }, Icon: lucide.SquareKanban, Variant: ui.ButtonSecondary, Size: ui.SizeSmall, OnPress: func() { app.Boards.AddIssue(core.Untracked(cx, issue)) }}
			},
		}
	}}
}

// issueWorkAction says that work on an issue has begun, and opens it.
func issueWorkAction(cx *core.Scope, app *state.AppState, issue func() protocol.ForgeIssue) core.Node {
	id := workspace.NonEmptyIssueID(core.Untracked(cx, issue))
	return core.Show{When: func() bool { _, ok := app.IssueWork(issue()); return ok }, Then: func(cx *core.Scope) core.Node {
		return motion.Action{TestID: "btn-issue-open-" + id, TextFunc: func() string { return locales.GitIssueInProgress(cx) }, Icon: lucide.ArrowRight, Variant: ui.ButtonGhost, Size: ui.SizeSmall, OnPress: func() { app.OpenIssueWork(core.Untracked(cx, issue)) }}
	}}
}
