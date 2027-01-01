package sidebar

import (
	"cmp"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/internal/ui/sidebar"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// workspaceCard is what the row of a workspace holds: the same lines as the card of a conversation, in the state of the whole workspace.
type workspaceCard struct {
	item    func() protocol.Workspace
	kind    func() state.AttentionKind
	summary func() sidebar.WsSessionSummary
	// session is the conversation that the card opens, which may be archived, nil for a workspace that has none.
	session   func() *protocol.SessionSnapshot
	title     func() string
	fullTitle func() string
	identity  func() string
	quiet     func() core.Color
	// lead is the glyph of the state, and status its word or the time. counts are the changed lines.
	lead, status, counts core.Node
	// placed leaves the project out below a heading that names it.
	placed bool
}

// statusNamesState reports whether the status of a row is a word for its state, and not a time.
func statusNamesState(app *state.AppState, w protocol.Workspace, kind state.AttentionKind) bool {
	switch kind {
	case state.AttentionPermission, state.AttentionQuestion, state.AttentionFailed, state.AttentionUsageLimited, state.AttentionSnoozed:
		return true
	}
	return !w.Archived && app.Shell.IsCompleted(w.ID)
}

// spokesman is the session that put its workspace into kind, which may be a subagent, or row, the one that the card opens.
func spokesman(app *state.AppState, wsID string, row *protocol.SessionSnapshot, kind state.AttentionKind) *protocol.SessionSnapshot {
	if row == nil || state.SessionAttention(*row) == kind || kind == state.AttentionIdle || kind == state.AttentionSnoozed {
		return row
	}
	// Of several it is the one that was active last, which a press on the card opens (AppState.OpenAttention).
	var speaks *protocol.SessionSnapshot
	all := app.Sessions.Get()
	for i := range all {
		if s := &all[i]; s.WorkspaceID == wsID && state.SessionAttention(*s) == kind && (speaks == nil || s.UpdatedAt.After(speaks.UpdatedAt)) {
			speaks = s
		}
	}
	return cmp.Or(speaks, row)
}

func (c workspaceCard) render(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	id := core.Untracked(cx, c.item).ID
	provider := core.NewMemo(cx, func() string {
		if s := c.session(); s != nil {
			return s.Provider
		}
		return ""
	})
	model := core.NewMemo(cx, func() string {
		if s := c.session(); s != nil {
			return app.ModelTitle(s.Provider, s.Model)
		}
		if _, known := app.LastConversation(id); known {
			return locales.SessionsEmpty(cx)
		}
		return ""
	})
	says := core.NewMemo(cx, func() string {
		kind := c.kind()
		if s := spokesman(app, id, c.session(), kind); s != nil {
			return cardSays(s, kind, c.fullTitle())
		}
		return ""
	})
	worded := func() bool { return statusNamesState(app, c.item(), c.kind()) }
	doing := core.NewMemo(cx, func() string { return rowActivityFromSummary(cx, c.summary(), c.kind()) })
	word := func() string {
		if c.kind() == state.AttentionIdle {
			return ""
		}
		return cmp.Or(doing.Get(), theme.AttentionLabel(cx, c.kind()))
	}
	plain := func() bool { return !worded() && word() == "" }
	ink := func() core.Color { return theme.AttentionColor(c.kind(), cx.Dark(), colors.Muted()) }
	branch := func() string {
		if !app.Shell.SidebarShowBranch.Get() || c.item().CurrentBranch() == c.fullTitle() {
			return ""
		}
		return shownBranch(sidebar.BranchOrKind(cx, c.item()))
	}
	project := func() string {
		if c.placed {
			return ""
		}
		name := app.ProjectName(c.item().ProjectID)
		if name != "" && branch() != "" {
			name += " ·"
		}
		return name
	}
	small := func(testID string, text func() string, ink func() core.Color, style core.Style) core.Node {
		style.FontSize = 11
		return core.Show{When: func() bool { return text() != "" }, Then: func(*core.Scope) core.Node {
			return core.Text{TestID: testID, ContentFunc: text, MaxLines: 1, Style: style, StyleFunc: theme.Colored(ink)}
		}}
	}
	// A card without a place has no line for it.
	placed := func() bool {
		w := c.item()
		st := w.CheckoutStatus
		return project() != "" || branch() != "" || c.identity() != "" || st != nil && st.Additions+st.Deletions > 0 || sidebar.UnmergedText(cx, w) != "" || shellkit.WorkspaceMuted(cx, c.item)() || len(app.RunningScriptsOf(id)) > 0 || app.Shell.SidebarShowSource.Get()
	}
	shrinks := core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}
	return core.View{Style: core.Style{Gap: 5, Padding: core.Symmetric(10, cardInset), FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, Children: []core.Node{
		// The time or the actions stand over the end of the first line.
		core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Height: core.Pt(18), Padding: core.Edges{Right: 50}, MinWidth: core.Pt(0)}, Children: []core.Node{
			core.Show{When: func() bool { return provider.Get() != "" }, Then: func(*core.Scope) core.Node {
				return core.Dynamic(func(*core.Scope) core.Node {
					return theme.ProviderMark{Provider: provider.Get(), Extends: app.ProviderExtends(provider.Get()), Size: 14}
				})
			}},
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 2, Height: core.Pt(18), CornerRadius: 9, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
				StyleFunc: func() core.Style {
					if plain() {
						return core.Style{}
					}
					return core.Style{Background: ui.Alpha(ink(), 0.12), Padding: core.Edges{Left: 5, Right: 7}}
				},
				Children: []core.Node{
					c.lead,
					core.Show{When: worded, Then: func(*core.Scope) core.Node { return c.status }},
					core.Show{When: func() bool { return !worded() && word() != "" }, Then: func(*core.Scope) core.Node {
						return core.Text{TestIDFunc: func() string {
							if doing.Get() != "" {
								return "ws-activity-" + id
							}
							return ""
						}, ContentFunc: word, MaxLines: 1, Style: core.Style{FontSize: 11, FontWeight: ui.Medium, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, StyleFunc: theme.Colored(ink)}
					}},
					core.Show{When: plain, Then: func(*core.Scope) core.Node { return small("", model.Get, colors.Muted, shrinks) }},
				}},
		}},
		cardTitle(cx, c.title),
		core.Show{When: func() bool { return c.item().Comment != "" }, Then: func(*core.Scope) core.Node {
			return core.Text{TestID: "ws-comment-" + id, ContentFunc: func() string { return c.item().Comment }, MaxLines: 1, Style: core.Style{FontSize: 12, LineHeight: 17, FontWeight: ui.Medium}, StyleFunc: theme.Colored(colors.Muted)}
		}},
		cardSpeech(cx, says.Get),
		core.Show{When: placed, Then: func(cx *core.Scope) core.Node {
			return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Height: core.Pt(15), MinWidth: core.Pt(0)}, Children: []core.Node{
				small("", project, colors.Muted, shrinks),
				core.Show{When: app.Shell.SidebarShowSource.Get, Then: func(cx *core.Scope) core.Node {
					return provenanceBadge(cx, app, c.item, c.summary, c.quiet)
				}},
				small("ws-identity-"+id, c.identity, colors.Muted, core.Style{FlexShrink: core.NoShrink, MaxWidth: core.Pct(36)}),
				small("ws-branch-"+id, branch, colors.Muted, shrinks),
				core.View{Style: core.Style{FlexGrow: 1}},
				rowMutedGlyph(cx, c.item),
				rowRunningGlyph(cx, app, c.item),
				rowUnmergedGlyph(cx, c.item, c.quiet),
				c.counts,
			}}
		}},
	}}
}

// shownBranch is branch as a card names it, "" for one that Kaji made up.
func shownBranch(branch string) string {
	if strings.HasPrefix(branch, "kaji/workspace-") {
		return ""
	}
	return branch
}
