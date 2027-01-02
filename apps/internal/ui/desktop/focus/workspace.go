package focus

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/packages/protocol"
	"slices"
	"strings"
)

// WorkspaceQuery outlives the picker while its destination is open. Paths from one host must not filter another host.
func WorkspaceQuery(cx *core.Scope, a *state.AppState) *core.Signal[string] {
	q := core.NewSignal(cx, "")
	cx.Effect(func() {
		_ = a.ActiveHostID.Get()
		q.Set("")
	})
	return q
}

// Workspaces keeps the selection with the active host. Follow-up actions use the checkout and permissions of the workspace the user opened.
func Workspaces(cx *core.Scope, a *state.AppState, q *core.Signal[string], choose func(string)) core.Node {
	list := func() []protocol.Workspace {
		var rows []protocol.Workspace
		for _, w := range a.Workspaces.Get() {
			if !w.Archived && Matches(a.WorkspaceChoice(w)+" "+w.Branch+" "+w.Cwd, q.Get()) {
				rows = append(rows, w)
			}
		}
		return rows
	}
	rows := core.NewMemoFunc(cx, list, func(a, b []protocol.Workspace) bool { return slices.EqualFunc(a, b, state.EqualWorkspace) })
	return core.View{Style: ui.FillRest, Children: []core.Node{
		Bar(Search(cx, q), motion.IconButton{TestID: "focus-project", Icon: lucide.FolderPlus, Size: 26, LabelFunc: func() string { return locales.FlowProjects(cx) }, OnPress: func() { a.Shell.AddProjectOpen.Set(true) }}),
		core.Scroll{Style: ui.FillRest, Children: []core.Node{core.Show{When: func() bool { return len(rows.Get()) == 0 }, Then: func(cx *core.Scope) core.Node {
			return core.View{TestID: "focus-no-workspaces", Children: []core.Node{Empty(cx, func() string {
				if strings.TrimSpace(q.Get()) != "" {
					return locales.FlowNoMatch(cx)
				}
				return locales.SidebarNoWorkspaces(cx)
			})}}
		}},
			core.EachFunc(rows.Get, func(w protocol.Workspace) string { return w.ID }, state.EqualWorkspace, func(cx *core.Scope, item func() protocol.Workspace, _ func() int) core.Node {
				return Entry(cx, "focus-workspace-"+item().ID, lucide.GitBranch, func() string { return a.WorkspaceChoice(item()) }, func() string {
					w := item()
					var parts []string
					switch a.WorkspaceAttentionKind(w) {
					case state.AttentionPermission, state.AttentionQuestion:
						parts = append(parts, locales.FlowAttention(cx))
					case state.AttentionWorking, state.AttentionUsageLimited:
						parts = append(parts, locales.FocusRunning(cx))
					case state.AttentionFailed:
						parts = append(parts, locales.FlowFailed(cx))
					}
					if w.Branch != "" && w.Branch != w.Title {
						parts = append(parts, w.Branch)
					}
					return strings.Join(parts, " · ")
				}, func() bool { return a.SelectedWorkspaceID.Get() == item().ID }, func() { choose(item().ID) })
			})}},
	}}
}
