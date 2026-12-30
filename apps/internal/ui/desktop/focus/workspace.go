package focus

import (
	"cmp"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/screens"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Workspaces keeps the selection with the active host. Follow-up actions use the checkout and permissions of the workspace the user opened.
func Workspaces(cx *core.Scope, a *state.AppState, choose func(string)) core.Node {
	q := core.NewSignal(cx, "")
	list := func() []protocol.Workspace {
		var rows []protocol.Workspace
		for _, w := range a.Workspaces.Get() {
			if !w.Archived && Matches(w.Title+" "+w.Branch, q.Get()) {
				rows = append(rows, w)
			}
		}
		return rows
	}
	return core.View{Style: ui.FillRest, Children: []core.Node{
		Bar(Search(cx, q), motion.IconButton{TestID: "focus-project", Icon: lucide.FolderPlus, Size: 26, LabelFunc: func() string { return locales.FlowProjects(cx) }, OnPress: func() { a.Shell.AddProjectOpen.Set(true) }}),
		core.Scroll{Style: ui.FillRest, Children: []core.Node{core.EachFunc(list, func(w protocol.Workspace) string { return w.ID }, screens.EqualWorkspace, func(cx *core.Scope, item func() protocol.Workspace, _ func() int) core.Node {
			return Entry(cx, "focus-workspace-"+item().ID, lucide.GitBranch, func() string { return cmp.Or(item().Title, item().Branch, item().Cwd) }, func() string { return item().Branch }, func() bool { return a.SelectedWorkspaceID.Get() == item().ID }, func() { choose(item().ID) })
		})}},
	}}
}
