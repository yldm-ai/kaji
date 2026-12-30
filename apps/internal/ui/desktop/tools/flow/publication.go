package flow

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/internal/ui/usageview"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const planLayout = "2006-01-02 15:04"

func plannedTime(p *protocol.BoardPublication) time.Time {
	if p == nil {
		return time.Time{}
	}
	t, _ := time.Parse(time.RFC3339, p.PlannedAt)
	return t.Local()
}

func localPlan(p *protocol.BoardPublication) string {
	if t := plannedTime(p); !t.IsZero() {
		return t.Format(planLayout)
	}
	return ""
}

const (
	planned = iota
	unscheduled
	published
)

// A task can be finished long before publication. Only a recorded live link moves it into results.
func publicationGroup(p *protocol.BoardPublication) int {
	switch {
	case p != nil && p.LiveURL != "":
		return published
	case p == nil || p.PlannedAt == "":
		return unscheduled
	default:
		return planned
	}
}

func agendaOrder(a, b protocol.BoardCard) int {
	x, y := publicationGroup(a.Publication), publicationGroup(b.Publication)
	if x != y {
		return cmp.Compare(x, y)
	}
	if x == published {
		return b.UpdatedAt.Compare(a.UpdatedAt)
	}
	return plannedTime(a.Publication).Compare(plannedTime(b.Publication))
}

func (f *flow) agenda(cx *core.Scope, cards func() []protocol.BoardCard) core.Node {
	colors := ui.ColorsOf(cx)
	now := usageview.MinuteClock(cx)
	ordered := core.NewMemoFunc(cx, func() []protocol.BoardCard {
		list := slices.Clone(cards())
		slices.SortStableFunc(list, agendaOrder)
		return list
	}, equalCards)
	return core.View{Style: ui.FillRest, Children: []core.Node{
		core.View{Style: core.Style{Direction: core.Row, Padding: core.Symmetric(8, 24), Gap: 16}, Children: []core.Node{
			theme.Textf(func() string { return locales.PubLocal(cx) }, 12, ui.Regular, colors.Muted),
			core.View{Style: ui.FillRest},
			theme.Textf(func() string {
				var views, conversions uint64
				var sawViews, sawConversions bool
				for _, c := range ordered.Get() {
					if p := c.Publication; p != nil && p.LiveURL != "" {
						if p.Views != "" {
							v, _ := strconv.ParseUint(p.Views, 10, 53)
							views += v
							sawViews = true
						}
						if p.Conversions != "" {
							v, _ := strconv.ParseUint(p.Conversions, 10, 53)
							conversions += v
							sawConversions = true
						}
					}
				}
				var totals []string
				if sawViews {
					totals = append(totals, locales.PubViews(cx)+"  "+strconv.FormatUint(views, 10))
				}
				if sawConversions {
					totals = append(totals, locales.PubConversions(cx)+"  "+strconv.FormatUint(conversions, 10))
				}
				return strings.Join(totals, "     ")
			}, 13, ui.Medium, colors.Text),
		}},
		divider(cx),
		core.Show{When: func() bool { return len(ordered.Get()) == 0 }, Then: func(cx *core.Scope) core.Node {
			return center(theme.Textf(func() string { return locales.PubEmpty(cx) }, 14, ui.Regular, colors.Muted))
		}, Else: func(cx *core.Scope) core.Node {
			return core.Scroll{Style: ui.FillRest, Children: []core.Node{
				core.EachFunc(ordered.Get, func(c protocol.BoardCard) string { return c.ID }, state.EqualBoardCard, func(cx *core.Scope, card func() protocol.BoardCard, _ func() int) core.Node {
					return f.publicationRow(cx, card, now.Get)
				}),
			}}
		}},
	}}
}

func (f *flow) publicationRow(cx *core.Scope, card func() protocol.BoardCard, now func() time.Time) core.Node {
	colors := ui.ColorsOf(cx)
	plan := func() *protocol.BoardPublication { return card().Publication }
	due := func() bool { return publicationGroup(plan()) == planned && !plannedTime(plan()).After(now()) }
	status := func() string {
		switch publicationGroup(plan()) {
		case published:
			return locales.PubPublished(cx)
		case unscheduled:
			return locales.PubDraft(cx)
		default:
			if due() {
				return locales.PubDue(cx)
			}
			return locales.PubScheduled(cx)
		}
	}
	tone := func() core.Color {
		if due() {
			return colors.Danger()
		}
		if plan() == nil {
			return colors.Muted()
		}
		return colors.Accent()
	}
	title := func() string { return card().Title }
	edit := func() string {
		if plan() == nil {
			return locales.PubNew(cx)
		}
		return locales.PubEdit(cx)
	}
	return core.View{Children: []core.Node{
		core.View{Style: core.Style{Direction: core.Row, Padding: core.Symmetric(9, 22), AlignItems: core.AlignCenter, Gap: 12}, Children: []core.Node{
			motion.Button{TestID: "publication-" + card().ID, LabelFunc: func() string { return edit() + " · " + title() }, Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 14, FlexGrow: 1, MinWidth: core.Pt(0), CornerRadius: 7, Padding: core.All(8)}, StyleFunc: func() core.Style { return core.Style{Hover: &core.Style{Background: colors.Hover()}} }, OnPress: func(core.PressEvent) { v := card(); f.editing.Set(&v) }, Children: []core.Node{
				core.View{Style: core.Style{Width: core.Pt(154), Gap: 4}, Children: []core.Node{
					theme.Textf(status, 13, ui.Semibold, tone),
					core.Show{When: func() bool { return localPlan(plan()) != "" }, Then: func(cx *core.Scope) core.Node {
						return theme.Textf(func() string { return localPlan(plan()) }, 12, ui.Regular, colors.Muted)
					}},
				}},
				core.View{Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 4}, Children: []core.Node{
					core.Text{ContentFunc: title, MaxLines: 1, Style: core.Style{FontSize: 15, FontWeight: ui.Semibold}, StyleFunc: theme.Colored(colors.Text)},
					core.Show{When: func() bool { return plan() != nil }, Then: func(cx *core.Scope) core.Node {
						return core.Text{ContentFunc: func() string {
							if p := plan(); p != nil {
								return p.Channel
							}
							return ""
						}, MaxLines: 1, Style: core.Style{FontSize: 13}, StyleFunc: theme.Colored(colors.Muted)}
					}},
				}},
				theme.Textf(func() string {
					p := plan()
					if p == nil {
						return locales.PubNew(cx)
					}
					var results []string
					if p.Views != "" {
						results = append(results, locales.PubViews(cx)+"  "+p.Views)
					}
					if p.Conversions != "" {
						results = append(results, locales.PubConversions(cx)+"  "+p.Conversions)
					}
					return strings.Join(results, "    ")
				}, 13, ui.Medium, colors.Muted),
				theme.Icon(lucide.ChevronRight, 16, colors.Muted),
			}},
			core.Show{When: func() bool { return publicationGroup(plan()) == published }, Then: func(cx *core.Scope) core.Node {
				return motion.IconButton{TestID: "pub-copy-" + card().ID, Icon: lucide.Copy, LabelFunc: func() string { return locales.PubCopy(cx) }, OnPress: func() {
					if p := plan(); p != nil {
						cx.SetClipboard(p.LiveURL)
					}
				}}
			}},
		}},
		divider(cx),
	}}
}

func (f *flow) publicationForm(cx *core.Scope) core.Node {
	open := func() bool { return f.editing.Get() != nil }
	return core.Show{When: open, Then: func(cx *core.Scope) core.Node {
		card := *f.editing.Get()
		colors := ui.ColorsOf(cx)
		draft := protocol.BoardPublication{}
		if card.Publication != nil {
			draft = *card.Publication
		}
		busy, confirm := core.NewSignal(cx, false), core.NewSignal(cx, false)
		problem := core.NewSignal(cx, "")
		channel := core.NewSignal(cx, draft.Channel)
		when := core.NewSignal(cx, localPlan(card.Publication))
		assets := core.NewSignal(cx, draft.Assets)
		link := core.NewSignal(cx, draft.LiveURL)
		views := core.NewSignal(cx, draft.Views)
		conversions := core.NewSignal(cx, draft.Conversions)
		notes := core.NewSignal(cx, draft.Notes)
		close := func() { f.editing.Set(nil) }
		submit := func(next *protocol.BoardPublication) {
			if busy.GetUntracked() || card.BoardID != f.board().ID {
				return
			}
			busy.Set(true)
			f.Boards.EditPublication(card, next, func(ok bool) {
				if cx.Disposed() {
					return
				}
				busy.Set(false)
				if ok {
					close()
				}
			})
		}
		save := func() {
			p := protocol.BoardPublication{Channel: strings.TrimSpace(channel.Get()), Assets: strings.TrimSpace(assets.Get()), LiveURL: strings.TrimSpace(link.Get()), Views: strings.TrimSpace(views.Get()), Conversions: strings.TrimSpace(conversions.Get()), Notes: strings.TrimSpace(notes.Get())}
			if raw := strings.TrimSpace(when.Get()); raw != "" {
				t, err := time.ParseInLocation(planLayout, raw, time.Local)
				if err != nil || t.Format(planLayout) != raw {
					problem.Set(locales.PubBadTime(cx))
					return
				}
				p.PlannedAt = t.UTC().Format(time.RFC3339)
				if raw == localPlan(card.Publication) {
					p.PlannedAt = draft.PlannedAt
				}
			}
			for _, url := range strings.Split(p.Assets+"\n"+p.LiveURL, "\n") {
				if s := strings.TrimSpace(url); s != "" && !protocol.PublicationLink(s) {
					problem.Set(locales.PubBadLink(cx))
					return
				}
			}
			for _, n := range []string{p.Views, p.Conversions} {
				if n != "" {
					if _, err := strconv.ParseUint(n, 10, 53); err != nil || p.LiveURL == "" {
						problem.Set(locales.PubBadCount(cx))
						return
					}
				}
			}
			if p.Validate() != nil {
				problem.Set(locales.PubInvalid(cx))
				return
			}
			submit(&p)
		}
		field := func(id string, label func(*core.Scope) string, v *core.Signal[string], multi bool, hint string) core.Node {
			name := func() string { return label(cx) }
			height := core.Points(34)
			if multi {
				height = 60
			}
			return core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0), Gap: 5}, Children: []core.Node{
				theme.Textf(name, 13, ui.Medium, colors.Text),
				motion.Input{TestID: "pub-" + id, Value: v.Get, OnChange: func(s string) { v.Set(s); problem.Set(""); confirm.Set(false) }, Disabled: busy.Get, Multiline: multi, LabelFunc: name, PlaceholderFunc: func() string { return hint }, Style: core.Style{Height: core.Pt(height)}},
			}}
		}
		row := func(nodes ...core.Node) core.Node {
			return core.View{Style: core.Style{Direction: core.Row, Gap: 14, FlexShrink: core.NoShrink}, Children: nodes}
		}
		return motion.Dialog{TestID: "pub-dialog", Open: open, TitleFunc: func() string { return card.Title }, OnOpenChange: func(v bool, _ base.Reason) {
			if !v && !busy.GetUntracked() {
				close()
			}
		}, Style: core.Style{Width: core.Pt(590)}, Children: []core.Node{
			core.Scroll{Style: core.Style{MaxHeight: core.Pt(378)}, Children: []core.Node{
				core.View{Style: core.Style{Gap: 12, Padding: core.All(4)}, Children: []core.Node{
					row(field("channel", locales.PubChannel, channel, false, ""), field("time", locales.PubTime, when, false, "YYYY-MM-DD HH:mm")),
					row(field("assets", locales.PubAssets, assets, true, "https://")),
					row(field("link", locales.PubLive, link, false, "https://")),
					row(field("views", locales.PubViews, views, false, ""), field("conversions", locales.PubConversions, conversions, false, "")),
					row(field("notes", locales.PubNotes, notes, true, "")),
				}},
			}},
			core.Show{When: func() bool { return problem.Get() != "" }, Then: func(cx *core.Scope) core.Node { return theme.Textf(problem.Get, 13, ui.Medium, colors.Danger) }},
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8}, Children: []core.Node{
				core.Show{When: func() bool { return card.Publication != nil }, Then: func(cx *core.Scope) core.Node {
					return motion.Action{TestID: "pub-remove", Variant: ui.ButtonGhost, Disabled: busy.Get, TextFunc: func() string {
						if confirm.Get() {
							return locales.PubConfirm(cx)
						}
						return locales.PubRemove(cx)
					}, OnPress: func() {
						if confirm.GetUntracked() {
							submit(nil)
						} else {
							confirm.Set(true)
						}
					}}
				}},
				core.View{Style: ui.FillRest},
				motion.Action{TestID: "pub-cancel", Variant: ui.ButtonOutline, Disabled: busy.Get, TextFunc: func() string { return locales.ActionCancel(cx) }, OnPress: close},
				motion.Action{TestID: "pub-save", Variant: ui.ButtonPrimary, Disabled: func() bool {
					return busy.Get() || strings.TrimSpace(channel.Get()) == "" || f.ConnStatus.Get() != "connected"
				}, TextFunc: func() string { return locales.ActionSave(cx) }, OnPress: save},
			}},
		}}
	}}
}
