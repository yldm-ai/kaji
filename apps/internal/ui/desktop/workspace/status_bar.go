package workspace

import (
	"slices"
	"strconv"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/internal/ui/workspace"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// noticeRow lays out a notice: what it says on the left, its own buttons on the right.
func noticeRow(testID string, children ...core.Node) core.Node {
	return core.View{
		TestID: testID,
		Style: core.Style{
			Direction:      core.Row,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifySpaceBetween,
			Padding:        core.Symmetric(6, 14),
			Gap:            10,
			MinWidth:       core.Pt(0),
		},
		Children: children,
	}
}

// noticeText is the words of a notice behind its icon. They take as many lines as they need, so that the notice's buttons stay inside a narrow window.
func noticeText(cx *core.Scope, icon core.Node, text func() string) core.Node {
	words := theme.Textf(text, 12, ui.Medium, ui.ColorsOf(cx).Text)
	words.Style.FlexShrink, words.Style.MinWidth = core.Shrink(1), core.Pt(0)
	return core.View{
		Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
		Children: []core.Node{icon, words},
	}
}

// statusBar is the one bar under the workspace header: it shows the most pressing notice with its buttons, and a "+n" that lists the others with theirs.
func statusBar(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	notices := core.NewMemoFunc(cx, func() []workspace.WorkspaceNotice {
		ws := app.SelectedWorkspace()
		var mirror *protocol.MirrorSnapshot
		if ws != nil {
			mirror = app.Mirror.ForWorkspace(*ws)
		}
		return workspace.WorkspaceNotices(ws, app.SelectedWorkspaceRecovery(), app.SelectedWorkspaceSetup(), mirror)
	}, slices.Equal)
	// top is the notice the bar shows, so the bar keeps its notice's view while the others come and go; rest are those under "+n".
	top := core.NewMemo(cx, func() workspace.WorkspaceNotice {
		if n := notices.Get(); len(n) > 0 {
			return n[0]
		}
		return workspace.NoticeArchived
	})
	rest := func() []workspace.WorkspaceNotice {
		if n := notices.Get(); len(n) > 1 {
			return n[1:]
		}
		return nil
	}
	notice := func(cx *core.Scope, n workspace.WorkspaceNotice) core.Node {
		switch n {
		case workspace.NoticeUntrusted:
			return untrustedWorkspaceBanner(cx, app)
		case workspace.NoticeRecovery:
			return recoveryBanner(cx, app)
		case workspace.NoticeSetup:
			return setupBanner(cx, app)
		case workspace.NoticeMirror:
			return mirrorBar(cx, app)
		}
		return archivedBanner(cx, app)
	}
	return core.Show{
		When: func() bool { return len(notices.Get()) > 0 },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				TestID: "workspace-status-bar",
				Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Borders: core.Edges{Bottom: 1}, FlexShrink: core.NoShrink},
				StyleFunc: func() core.Style {
					return core.Style{Background: colors.Inset(), BorderColors: core.EdgeColors{Bottom: colors.Line()}}
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
						Children: []core.Node{
							core.Dynamic(func(cx *core.Scope) core.Node { return notice(cx, top.Get()) }),
						},
					},
					core.Show{
						When: func() bool { return len(rest()) > 0 },
						Then: func(cx *core.Scope) core.Node {
							// The list's open state lives as long as the "+n", so that it does not open by itself in the next workspace with several notices.
							moreOpen := core.NewSignal(cx, false)
							return core.View{
								Style: core.Style{Padding: core.Edges{Right: 10}, FlexShrink: core.NoShrink},
								Children: []core.Node{
									ui.Popover{
										TestID:       "workspace-status-more",
										Open:         moreOpen.Get,
										OnOpenChange: func(o bool, _ base.Reason) { moreOpen.Set(o) },
										Placement:    core.PlaceBottom,
										Align:        core.AlignEnd,
										LabelFunc:    func() string { return locales.WorkspaceStatusMore(cx, len(rest())) },
										Trigger: ui.Button{
											TextFunc: func() string { return "+" + strconv.Itoa(len(rest())) },
											Variant:  ui.ButtonGhost,
											Size:     ui.SizeSmall,
										},
										Style: core.Style{Padding: core.All(4), Gap: 0, MinWidth: core.Pt(420), MaxWidth: core.Pt(560)},
										Children: []core.Node{
											core.Each(rest, func(n workspace.WorkspaceNotice) int { return int(n) },
												func(cx *core.Scope, item func() workspace.WorkspaceNotice, _ func() int) core.Node {
													return notice(cx, item())
												}),
										},
									},
								},
							}
						},
					},
				},
			}
		},
	}
}

// archivedBanner is the status bar's notice of an archived workspace, with one-click restore.
func archivedBanner(cx *core.Scope, app *state.AppState) core.Node {
	return noticeRow("archived-workspace-banner",
		noticeText(cx, theme.Icon(lucide.Archive, 14, func() core.Color { return core.RGB(0xd97706) }), func() string { return locales.ArchivedWorkspaceBanner(cx) }),
		motion.Action{
			TestID:   "btn-unarchive-workspace",
			TextFunc: func() string { return locales.ActionUnarchive(cx) },
			Icon:     lucide.RotateCcw,
			Variant:  ui.ButtonSecondary,
			Size:     ui.SizeSmall,
			OnPress: func() {
				if ws := app.SelectedWorkspace(); ws != nil {
					app.UnarchiveWorkspace(ws.ID)
				}
			},
		},
	)
}
