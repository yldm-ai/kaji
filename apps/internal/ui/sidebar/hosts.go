package sidebar

import (
	"slices"
	"strconv"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
)

// HostGroupKind is the most urgent of what a host's workspaces wait on, which its name shows while they are folded (tracked).
func HostGroupKind(app *state.AppState, h state.HostGroup) state.AttentionKind {
	kind := state.AttentionIdle
	for _, hw := range h.Workspaces {
		k, _ := app.HostWorkspaceAttention(hw)
		kind = min(kind, k)
	}
	return kind
}

// HostGroupLabel is what assistive technology reads for a host's group.
func HostGroupLabel(cx *core.Scope, h state.HostGroup) string {
	label := h.Name
	if n := len(h.Workspaces); n > 0 {
		label += ", " + strconv.Itoa(n)
	}
	if h.Offline {
		label += ", " + locales.HostDisconnected(cx)
	}
	return label
}

// HoldHosts is what list has for the sidebar's filter (tracked), held in place while the sidebar's own list is (state.ShellUIState.FreezeSidebar), so that no row moves under a pointer or a finger: hosts and workspaces show their fresh data, those that are gone leave, a new workspace waits and a new host comes last. Another filter or active host lists them anew.
func HoldHosts(cx *core.Scope, app *state.AppState, list func(filter string) []state.HostGroup) func() []state.HostGroup {
	var held []state.HostGroup
	var filter, active string
	return core.NewMemoFunc(cx, func() []state.HostGroup {
		query, host := app.SidebarFilter.Get(), app.ActiveHostID.Get()
		fresh := list(query)
		if app.Shell.SidebarFrozen.Get() == nil || query != filter || host != active {
			held, filter, active = slices.Clone(fresh), query, host
			return fresh
		}
		var shown []state.HostGroup
		shown, held = holdHosts(fresh, held)
		return shown
	}, func(a, b []state.HostGroup) bool { return slices.EqualFunc(a, b, state.EqualHostGroup) }).Get
}

// holdHosts gives fresh the order of held. The second result is held with the hosts that came since, and with the workspaces of those that had none to show, whose first list is not new, only loaded late.
func holdHosts(fresh, held []state.HostGroup) (shown, next []state.HostGroup) {
	next = slices.Clone(held)
	for i, was := range held {
		at := slices.IndexFunc(fresh, func(h state.HostGroup) bool { return h.ID == was.ID })
		if at < 0 {
			continue
		}
		now := fresh[at]
		byID := make(map[string]state.HostWorkspace, len(now.Workspaces))
		for _, w := range now.Workspaces {
			byID[w.Workspace.ID] = w
		}
		var rows []state.HostWorkspace
		for _, w := range was.Workspaces {
			if w, ok := byID[w.Workspace.ID]; ok {
				rows = append(rows, w)
			}
		}
		if len(rows) == 0 {
			next[i].Workspaces = now.Workspaces
		} else {
			now.Workspaces = rows
		}
		shown = append(shown, now)
	}
	for _, h := range fresh {
		if !slices.ContainsFunc(held, func(was state.HostGroup) bool { return was.ID == h.ID }) {
			shown, next = append(shown, h), append(next, h)
		}
	}
	return shown, next
}
