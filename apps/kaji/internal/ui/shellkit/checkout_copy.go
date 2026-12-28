package shellkit

import (
	"strconv"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// CheckoutCopyItems are the items of a workspace's menu that copy the name of its branch and the number of its change request, each while there is one (tracked). testID names an item by its action. closeThen closes the menu before an item runs.
func CheckoutCopyItems(cx *core.Scope, app *state.AppState, ws func() protocol.Workspace, testID func(action string) string, closeThen func(func()) func()) core.Node {
	branch := func() string {
		w := ws()
		if st := w.CheckoutStatus; st != nil && st.Branch != "" {
			return st.Branch
		}
		return w.Branch
	}
	// The name says which kind of change request it is, the number alone is what a message or a command line takes.
	request := func() (name, number string) {
		st := ws().CheckoutStatus
		if st == nil || st.PullRequest == nil || st.PullRequest.Number == 0 {
			return "", ""
		}
		def := protocol.LookupForgeDefinition(st.PullRequest.Forge)
		if st.PullRequest.Forge == "" {
			def = protocol.LookupForgeDefinition("github")
		}
		number = def.ChangeRequestPrefix + strconv.Itoa(st.PullRequest.Number)
		return def.ChangeRequestAbbrev + " " + number, number
	}
	copied := func(text string) {
		app.Scope.SetClipboard(text)
		app.NotifyInfo(locales.ShellCopied(app.Scope, text))
	}
	return core.Group{
		core.Show{When: func() bool { return branch() != "" }, Then: func(cx *core.Scope) core.Node {
			return motion.MenuItem{
				TestID:   testID("copy-branch"),
				Icon:     lucide.GitBranch,
				TextFunc: func() string { return locales.WorkspaceCopyBranch(cx) },
				OnSelect: closeThen(func() { copied(core.Untracked(app.Scope, branch)) }),
			}
		}},
		core.Show{When: func() bool { name, _ := request(); return name != "" }, Then: func(cx *core.Scope) core.Node {
			return motion.MenuItem{
				TestID:   testID("copy-change-request"),
				Icon:     lucide.GitPullRequest,
				TextFunc: func() string { name, _ := request(); return locales.WorkspaceCopyChangeRequest(cx, name) },
				OnSelect: closeThen(func() {
					_, number := request()
					copied(number)
				}),
			}
		}},
	}
}
