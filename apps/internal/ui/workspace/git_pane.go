package workspace

import (
	"fmt"
	"strconv"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// PullLabel is Pull with the number of commits it brings.
func PullLabel(cx *core.Scope, app *state.AppState) string {
	if st := app.CheckoutStatus.Get(); st != nil && st.Behind > 0 {
		return locales.GitPullCount(cx, strconv.Itoa(st.Behind))
	}
	return locales.GitPull(cx)
}

// NoIssuesText says why the task drawer lists nothing: what kept the issues of its source from being read, or that there are none (tracked).
func NoIssuesText(cx *core.Scope, app *state.AppState) string {
	source := app.TaskDrawer.Get()
	switch err := app.IssueRead(source).Err; {
	case err != "":
		return err
	case source == state.TaskSourceLinear, source == state.TaskSourceJira:
		return locales.TaskBoardEmpty(cx)
	}
	return locales.GitIssuesEmpty(cx)
}

func NonEmptyIssueID(issue protocol.ForgeIssue) string {
	if issue.Identifier != "" {
		return issue.Identifier
	}
	return fmt.Sprintf("#%d", issue.Number)
}
