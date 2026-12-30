package flow

import (
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/ui/desktop/workspace"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/screens"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func (f *flow) open(c protocol.BoardCard) {
	if !c.Started() {
		f.form.Set(&c)
		return
	}
	f.Boards.ProjectID.Set(f.board().ProjectID)
	f.focus.Set(c.ID)
}

func (f *flow) selected() protocol.BoardCard {
	id := f.focus.Get()
	for _, c := range f.cards() {
		if c.ID == id {
			return c
		}
	}
	return protocol.BoardCard{}
}

func (f *flow) warning(cx *core.Scope) core.Node {
	return core.Show{When: func() bool { return f.board().AutoRun.Enabled }, Then: func(cx *core.Scope) core.Node {
		return theme.Textf(func() string { return locales.FlowAuto(cx) }, 13, ui.Medium, ui.ColorsOf(cx).Accent)
	}}
}

func (f *flow) cardForm(cx *core.Scope) core.Node {
	showing := func() bool { return f.form.Get() != nil }
	close := func() { f.form.Set(nil) }
	return core.Show{When: showing, Then: func(cx *core.Scope) core.Node {
		c := *f.form.Get()
		return motion.Dialog{TestID: "flow-form", Open: showing, OnOpenChange: func(v bool, _ base.Reason) {
			if !v {
				close()
			}
		}, TitleFunc: func() string {
			if c.ID != "" {
				return locales.BoardCardEdit(cx)
			}
			return locales.FlowNew(cx)
		}, Style: core.Style{Width: core.Pt(560)}, Children: []core.Node{
			f.warning(cx),
			screens.BoardCardForm(cx, f.AppState, c, func(card protocol.BoardCard, done func(bool)) {
				if card.BoardID != f.board().ID {
					done(false)
					return
				}
				f.Boards.EditCard(card, done)
			}, func() { f.clearFilters(); close() }),
		}}
	}}
}

func (f *flow) detail(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	card := f.selected
	changes := core.NewSignal(cx, false)
	diff := changes.Get
	linked := func() bool {
		c := card()
		return c.SessionID != "" && c.WorkspaceID != "" && f.SelectedSessionID.Get() == c.SessionID && f.SelectedWorkspaceID.Get() == c.WorkspaceID
	}
	opened := ""
	cx.Effect(func() {
		if f.focus.Get() == "" {
			return
		}
		c := card()
		switch {
		case c.ID == "":
			cx.Untrack(f.back)
		case linked():
			opened = c.SessionID
		case c.SessionID == "" || f.Session(c.SessionID) == nil:
		case c.SessionID != opened:
			cx.Untrack(func() { f.OpenSession(c.SessionID) })
		case f.SelectedSessionID.Get() != "":
			// The user chose another session, such as in the command center. The workspace shows it.
			f.focus.Set("")
		}
	})
	key := reviewKey{f.ActiveHostID.GetUntracked(), core.Untracked(cx, f.board).ID, f.focus.GetUntracked()}
	draft, ok := f.reviews[key]
	if !ok {
		draft = reviewDraft{core.NewSignal(f.Scope, ""), core.NewSignal(f.Scope, false)}
		f.reviews[key] = draft
	}
	feedback, busy := draft.text, draft.sending
	cx.Cleanup(func() {
		if !busy.GetUntracked() && feedback.GetUntracked() == "" {
			delete(f.reviews, key)
		}
	})
	return core.View{TestID: "flow-detail", Style: ui.FillRest, Children: []core.Node{
		core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12, Padding: core.Symmetric(12, 18)}, Children: []core.Node{
			motion.Action{TestID: "flow-back", Icon: lucide.ArrowLeft, TextFunc: func() string { return locales.FlowReturn(cx) }, Variant: ui.ButtonGhost, OnPress: f.back},
			core.Text{ContentFunc: func() string { return card().Title }, MaxLines: 1, Style: core.Style{FontWeight: ui.Semibold, FontSize: 16, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, StyleFunc: theme.Colored(colors.Text)},
			core.Show{When: linked, Then: func(cx *core.Scope) core.Node {
				return motion.Action{TestID: "flow-changes", TextFunc: func() string {
					if diff() {
						return locales.PaneChat(cx)
					}
					return locales.FlowChanges(cx)
				}, Icon: lucide.GitBranch, Variant: ui.ButtonOutline, OnPress: func() {
					changes.Set(!changes.GetUntracked())
				}}
			}},
		}},
		divider(cx),
		core.View{Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), Direction: core.Row}, Children: []core.Node{
			core.Scroll{Style: core.Style{Width: core.Pt(320), FlexShrink: core.NoShrink}, StyleFunc: func() core.Style { return core.Style{Background: colors.Inset()} }, Children: []core.Node{
				core.View{Style: core.Style{Padding: core.All(18), Gap: 15}, Children: []core.Node{
					core.Dynamic(func(cx *core.Scope) core.Node {
						c := card()
						status := laneOf(c, f.Session(c.SessionID))
						for _, l := range lanes {
							if l.id == status {
								return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8}, Children: []core.Node{
									theme.Icon(l.icon, 16, func() core.Color { return l.color }),
									theme.Textf(func() string { return l.label(cx) }, 14, ui.Semibold, colors.Text),
								}}
							}
						}
						return core.Group{}
					}),
					core.Show{When: linked, Then: func(cx *core.Scope) core.Node {
						branch := func() string {
							if ws := f.SelectedWorkspace(); ws != nil {
								return ws.Branch
							}
							return ""
						}
						return core.Show{When: func() bool { return branch() != "" }, Then: func(cx *core.Scope) core.Node {
							return core.View{Style: core.Style{Direction: core.Row, Gap: 8, AlignItems: core.AlignCenter}, Children: []core.Node{
								theme.Icon(lucide.GitBranch, 15, colors.Muted),
								core.Text{ContentFunc: branch, MaxLines: 2, Style: core.Style{FontSize: 13, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, StyleFunc: theme.Colored(colors.Muted)},
							}}
						}}
					}},
					core.Show{When: func() bool { return diff() || !linked() }, Then: func(cx *core.Scope) core.Node {
						return core.Group{
							theme.Textf(func() string { return locales.BoardCardPrompt(cx) }, 13, ui.Semibold, colors.Muted),
							theme.Textf(func() string { return protocol.BoardCardRunPrompt(card()) }, 14, ui.Regular, colors.Text),
						}
					}},
					core.Show{When: func() bool { return card().Error != "" }, Then: func(cx *core.Scope) core.Node {
						return theme.Textf(func() string { return card().Error }, 13, ui.Medium, colors.Danger)
					}},
					core.Show{When: func() bool { return card().Status == protocol.BoardInReview }, Then: func(cx *core.Scope) core.Node {
						send := func() {
							msg := strings.TrimSpace(feedback.GetUntracked())
							if msg == "" || busy.GetUntracked() {
								return
							}
							busy.Set(true)
							f.Boards.SendBack(card().ID, msg, func(ok bool) {
								busy.Set(false)
								if ok {
									feedback.Set("")
								}
							})
						}
						label := func() string { return locales.BoardCardSendBackPlaceholder(cx) }
						return core.Group{
							divider(cx),
							core.Show{When: diff, Then: func(cx *core.Scope) core.Node {
								return core.Group{
									theme.Textf(func() string { return locales.FlowSummary(cx) }, 13, ui.Semibold, colors.Muted),
									core.Text{ContentFunc: func() string { return protocol.PlainMarkdown(card().LastMessage) }, MaxLines: 8, Style: core.Style{FontSize: 13, LineHeight: 19}, StyleFunc: theme.Colored(colors.Text)},
								}
							}},
							motion.Input{TestID: "flow-feedback", Value: feedback.Get, OnChange: feedback.Set, PlaceholderFunc: label, LabelFunc: label, Disabled: busy.Get},
							motion.Action{TestID: "flow-revise", TextFunc: func() string { return locales.BoardCardSendBack(cx) }, Icon: lucide.Undo2, Variant: ui.ButtonOutline, Disabled: func() bool { return busy.Get() || strings.TrimSpace(feedback.Get()) == "" || card().SessionID == "" }, OnPress: send},
							core.Show{When: func() bool { return f.board().ClosesIssue(card()) }, Then: func(cx *core.Scope) core.Node {
								return theme.Textf(func() string {
									if issue := card().Issue; issue != nil {
										return locales.BoardCardClosesIssue(cx, issue.Ref())
									}
									return ""
								}, 12, ui.Medium, colors.Accent)
							}},
							core.Show{When: func() bool {
								ws := f.SelectedWorkspace()
								return f.board().ArchiveOnAccept && ws != nil && ws.BoardCardID == card().ID
							}, Then: func(cx *core.Scope) core.Node {
								return theme.Textf(func() string { return locales.BoardArchiveOnAccept(cx) }, 12, ui.Medium, colors.Accent)
							}},
							motion.Action{TestID: "flow-accept", TextFunc: func() string { return locales.FlowAccept(cx) }, Icon: lucide.Check, Variant: ui.ButtonPrimary, Disabled: func() bool {
								return busy.Get() || strings.TrimSpace(feedback.Get()) != "" || laneOf(card(), f.Session(card().SessionID)) == waiting
							}, OnPress: func() { f.Boards.Accept(card().ID) }},
						}
					}},
					core.Show{When: linked, Then: func(cx *core.Scope) core.Node { return workspace.PrimaryAction(cx, f.AppState) }},
				}},
			}},
			core.View{Style: ui.FillRest, Children: []core.Node{
				core.Show{When: linked, Then: func(cx *core.Scope) core.Node {
					return core.Show{When: diff, Then: func(cx *core.Scope) core.Node { return workspace.ChangesPane(cx, f.AppState) }, Else: func(cx *core.Scope) core.Node {
						return workspace.ConversationColumn(cx, f.AppState, func(cx *core.Scope) core.Node { return core.Group{} })
					}}
				}, Else: func(cx *core.Scope) core.Node {
					return center(theme.Textf(func() string { return protocol.PlainMarkdown(card().LastMessage) }, 14, ui.Regular, colors.Muted))
				}},
			}},
		}},
	}}
}
