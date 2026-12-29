package sidebar

import (
	"slices"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// SectionWaits is the most urgent thing that waits on the user behind the folded header of section, AttentionIdle when nothing does or the section is open.
func (idx *SidebarIndex) SectionWaits(cx *core.Scope, section func() state.SidebarSection) func() state.AttentionKind {
	sh := idx.app.Shell
	return idx.waits(cx, func() []protocol.Workspace {
		sec := section()
		if !sh.SectionCollapsed(sec.Key) {
			return nil
		}
		return SectionWorkspaces(idx.app, sec)
	})
}

// SectionWorkspaces are the workspaces of section with those that its folded parent workspaces hide.
func SectionWorkspaces(app *state.AppState, section state.SidebarSection) []protocol.Workspace {
	rows := section.Workspaces
	for _, w := range section.Workspaces {
		if section.Children[w.ID] > 0 && app.Shell.SectionCollapsed(state.WorkspaceTreeKey(w.ID)) {
			rows = slices.Concat(rows, state.NestedUnder(app.Workspaces.Get(), w.ID))
		}
	}
	return rows
}

// NestedWaits is SectionWaits for the workspaces nested under wsID, while they are folded away.
func (idx *SidebarIndex) NestedWaits(cx *core.Scope, wsID string) func() state.AttentionKind {
	return idx.waits(cx, func() []protocol.Workspace {
		if !idx.app.Shell.SectionCollapsed(state.WorkspaceTreeKey(wsID)) {
			return nil
		}
		return state.NestedUnder(idx.app.Workspaces.Get(), wsID)
	})
}

func (idx *SidebarIndex) waits(cx *core.Scope, hidden func() []protocol.Workspace) func() state.AttentionKind {
	return core.NewMemo(cx, func() state.AttentionKind {
		most := state.AttentionIdle
		rows := hidden()
		if len(rows) == 0 {
			return most
		}
		idx.version.Get()
		now := idx.Now.Get()
		for _, w := range rows {
			if k := kindFromSummary(w, idx.currentSummary(w.ID), now); k.NeedsUser() && k < most && !idx.app.Shell.IsCompleted(w.ID) {
				most = k
			}
		}
		return most
	}).Get
}

// WaitsGlyph shows what SectionWaits or NestedWaits found, and nothing while nothing waits. The control it is in says it to assistive technology (WithWaits).
func WaitsGlyph(cx *core.Scope, testID string, kind func() state.AttentionKind, size core.Points) core.Node {
	return core.Show{When: func() bool { return kind().NeedsUser() }, Then: func(cx *core.Scope) core.Node {
		return core.Icon{
			TestID:    testID,
			SVGFunc:   func() *core.SVG { return theme.AttentionGlyph(kind())() },
			Style:     core.Style{Width: core.Pt(size), Height: core.Pt(size), FlexShrink: core.NoShrink},
			StyleFunc: func() core.Style { return core.Style{Color: theme.AttentionColor(kind(), cx.Dark(), core.Transparent)} },
		}
	}}
}

// WithWaits adds to a control's label what waits behind it.
func WithWaits(cx *core.Scope, label string, kind state.AttentionKind) string {
	if !kind.NeedsUser() {
		return label
	}
	return label + ", " + theme.AttentionLabel(cx, kind)
}
