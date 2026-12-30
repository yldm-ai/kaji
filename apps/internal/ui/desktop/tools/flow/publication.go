package flow

import (
	"bytes"
	"cmp"
	"encoding/csv"
	"maps"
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
	dueNow
	allPublications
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

func publicationStatus(p *protocol.BoardPublication, now time.Time) int {
	g := publicationGroup(p)
	if g == planned && !plannedTime(p).After(now) {
		return dueNow
	}
	return g
}

func statusLabel(cx *core.Scope, status int) string {
	switch status {
	case published:
		return locales.PubPublished(cx)
	case unscheduled:
		return locales.PubDraft(cx)
	case planned:
		return locales.PubScheduled(cx)
	case dueNow:
		return locales.PubDue(cx)
	default:
		return locales.SearchScopeAll(cx)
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
	filter := f.publicationFilter
	ordered := core.NewMemoFunc(cx, func() []protocol.BoardCard {
		list := slices.Clone(cards())
		if selected := filter.Get(); selected != allPublications {
			list = slices.DeleteFunc(list, func(c protocol.BoardCard) bool {
				return publicationStatus(c.Publication, now.Get()) != selected
			})
		}
		slices.SortStableFunc(list, agendaOrder)
		return list
	}, equalCards)
	return core.View{Style: ui.FillRest, Children: []core.Node{
		core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Padding: core.Symmetric(8, 22), Gap: 12}, Children: []core.Node{
			motion.Select[int]{
				TestID: "pub-filter", Value: filter.Get, OnChange: filter.Set, LabelFunc: func() string { return locales.DaemonStatus(cx) },
				Style: core.Style{Width: core.Pt(148)},
				OptionsFunc: func() []ui.Option[int] {
					return []ui.Option[int]{
						{Value: allPublications, Label: statusLabel(cx, allPublications), TestID: "pub-all"},
						{Value: dueNow, Label: statusLabel(cx, dueNow), TestID: "pub-due"},
						{Value: planned, Label: statusLabel(cx, planned), TestID: "pub-planned"},
						{Value: unscheduled, Label: statusLabel(cx, unscheduled), TestID: "pub-draft"},
						{Value: published, Label: statusLabel(cx, published), TestID: "pub-published"},
					}
				},
			},
			motion.Badge{TextFunc: func() string { return strconv.Itoa(len(ordered.Get())) }},
			theme.Textf(func() string { return locales.PubLocal(cx) }, 12, ui.Regular, colors.Muted),
			core.View{Style: ui.FillRest},
			core.Text{TestID: "pub-totals", MaxLines: 1, Style: core.Style{FontSize: 13, FontWeight: ui.Medium}, StyleFunc: theme.Colored(colors.Text), ContentFunc: func() string {
				reports := 0
				var views, conversions uint64
				var sawViews, sawConversions bool
				for _, c := range ordered.Get() {
					if p := c.Publication; p != nil && p.LiveURL != "" && (p.Views != "" || p.Conversions != "") {
						reports++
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
				if reports < 2 {
					return ""
				}
				var totals []string
				if sawViews {
					totals = append(totals, locales.PubViews(cx)+"  "+strconv.FormatUint(views, 10))
				}
				if sawConversions {
					totals = append(totals, locales.PubConversions(cx)+"  "+strconv.FormatUint(conversions, 10))
				}
				return strings.Join(totals, "     ")
			}},
			motion.Action{TestID: "pub-export", Icon: lucide.Download, Size: ui.SizeSmall, Variant: ui.ButtonOutline, TextFunc: func() string { return locales.DataFileExport(cx) + " (CSV)" }, Disabled: func() bool { return len(ordered.Get()) == 0 }, OnPress: func() {
				f.exportPublications(cx, ordered.Get(), now.Get())
			}},
		}},
		divider(cx),
		core.Show{When: func() bool { return len(ordered.Get()) == 0 }, Then: func(cx *core.Scope) core.Node {
			return center(theme.Textf(func() string {
				if filter.Get() != allPublications || strings.TrimSpace(f.query.Get()) != "" {
					return locales.FlowNoMatch(cx)
				}
				return locales.PubEmpty(cx)
			}, 14, ui.Regular, colors.Muted))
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
	status := func() string { return statusLabel(cx, publicationStatus(plan(), now())) }
	tone := func() core.Color {
		if publicationStatus(plan(), now()) == dueNow {
			return colors.Danger()
		}
		if plan() == nil {
			return colors.Muted()
		}
		return colors.Accent()
	}
	title := func() string { return card().Title }
	hasDraft := func() bool {
		c := card()
		return f.plans.Get()[reviewKey{f.ActiveHostID.Get(), c.BoardID, c.ID}] != nil
	}
	edit := func() string {
		if hasDraft() {
			return locales.HomeDraft(cx)
		}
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
					if hasDraft() || p == nil {
						return edit()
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

func (f *flow) exportPublications(cx *core.Scope, cards []protocol.BoardCard, now time.Time) {
	header := [9]string{locales.BoardCardTitle(cx), locales.DaemonStatus(cx), locales.PubChannel(cx), locales.PubTime(cx), locales.PubAssets(cx), locales.PubLive(cx), locales.PubViews(cx), locales.PubConversions(cx), locales.PubNotes(cx)}
	data, err := publicationCSV(cards, header, func(p *protocol.BoardPublication) string { return statusLabel(cx, publicationStatus(p, now)) })
	if err != nil {
		f.NotifyError(err.Error())
		return
	}
	cx.SaveFile(core.SaveOptions{Name: "publications-" + now.Format("2006-01-02") + ".csv", MIME: "text/csv", Data: data}, func(_ bool, _ string, err error) {
		if err != nil && !cx.Disposed() {
			f.NotifyError(err.Error())
		}
	})
}

func publicationCSV(cards []protocol.BoardCard, header [9]string, status func(*protocol.BoardPublication) string) ([]byte, error) {
	var out bytes.Buffer
	out.WriteString("\ufeff")
	w := csv.NewWriter(&out)
	if err := w.Write(header[:]); err != nil {
		return nil, err
	}
	for _, card := range cards {
		row := [9]string{card.Title, status(card.Publication)}
		if p := card.Publication; p != nil {
			row[2], row[3], row[4], row[5] = p.Channel, localPlan(p), p.Assets, p.LiveURL
			row[6], row[7], row[8] = p.Views, p.Conversions, p.Notes
		}
		// CSV quoting alone does not keep a spreadsheet from evaluating a task title or a note.
		for i, field := range row {
			if text := strings.TrimSpace(field); text != "" && strings.IndexByte("=+-@", text[0]) >= 0 {
				row[i] = "'" + field
			}
		}
		if err := w.Write(row[:]); err != nil {
			return nil, err
		}
	}
	w.Flush()
	return out.Bytes(), w.Error()
}

// Keep incomplete input, including a partially typed local time, out of the published record.
type publicationDraft struct {
	base                                                   *protocol.BoardPublication
	channel, when, assets, link, views, conversions, notes *core.Signal[string]
	busy, saved                                            *core.Signal[bool]
}

func (b *Board) setPlan(key reviewKey, draft *publicationDraft) {
	plans := b.plans.GetUntracked()
	if plans[key] == draft {
		return
	}
	next := maps.Clone(plans)
	if draft == nil {
		delete(next, key)
	} else {
		next[key] = draft
	}
	b.plans.Set(next)
}

func newPublicationDraft(cx *core.Scope, p *protocol.BoardPublication) *publicationDraft {
	var initial protocol.BoardPublication
	if p != nil {
		initial = *p
	}
	return &publicationDraft{
		base:    p,
		channel: core.NewSignal(cx, initial.Channel), when: core.NewSignal(cx, localPlan(p)),
		assets: core.NewSignal(cx, initial.Assets), link: core.NewSignal(cx, initial.LiveURL),
		views: core.NewSignal(cx, initial.Views), conversions: core.NewSignal(cx, initial.Conversions),
		notes: core.NewSignal(cx, initial.Notes), busy: core.NewSignal(cx, false), saved: core.NewSignal(cx, false),
	}
}

func (d *publicationDraft) dirty() bool {
	var p protocol.BoardPublication
	if d.base != nil {
		p = *d.base
	}
	return d.channel.Get() != p.Channel || d.when.Get() != localPlan(d.base) || d.assets.Get() != p.Assets || d.link.Get() != p.LiveURL || d.views.Get() != p.Views || d.conversions.Get() != p.Conversions || d.notes.Get() != p.Notes
}

// Merge independent edits only. The dispatcher still compares the latest snapshot under its lock.
func mergePublication(base, mine, latest *protocol.BoardPublication) (*protocol.BoardPublication, bool) {
	if state.EqualPtr(base, latest) || state.EqualPtr(mine, latest) {
		return mine, true
	}
	if base == nil || mine == nil || latest == nil {
		return nil, false
	}
	// A new URL and measurements for the previous URL do not belong together.
	if mine.LiveURL != latest.LiveURL && (mine.LiveURL != base.LiveURL && (latest.Views != base.Views || latest.Conversions != base.Conversions) ||
		latest.LiveURL != base.LiveURL && (mine.Views != base.Views || mine.Conversions != base.Conversions)) {
		return nil, false
	}
	out := *mine
	merge := func(field *string, original, remote string) bool {
		if *field == original {
			*field = remote
		}
		return remote == original || remote == *field
	}
	if !merge(&out.Channel, base.Channel, latest.Channel) ||
		!merge(&out.PlannedAt, base.PlannedAt, latest.PlannedAt) ||
		!merge(&out.Assets, base.Assets, latest.Assets) ||
		!merge(&out.LiveURL, base.LiveURL, latest.LiveURL) ||
		!merge(&out.Views, base.Views, latest.Views) ||
		!merge(&out.Conversions, base.Conversions, latest.Conversions) ||
		!merge(&out.Notes, base.Notes, latest.Notes) {
		return nil, false
	}
	return &out, true
}

func (f *flow) publicationForm(cx *core.Scope) core.Node {
	open := func() bool { return f.editing.Get() != nil }
	return core.Dynamic(func(cx *core.Scope) core.Node {
		selected := f.editing.Get()
		if selected == nil {
			return core.Group{}
		}
		card := *selected
		key := reviewKey{f.ActiveHostID.GetUntracked(), card.BoardID, card.ID}
		colors := ui.ColorsOf(cx)
		draft := f.plans.GetUntracked()[key]
		if draft == nil {
			draft = newPublicationDraft(f.Scope, card.Publication)
		}
		busy := draft.busy
		channel, when, assets, link := draft.channel, draft.when, draft.assets, draft.link
		views, conversions, notes := draft.views, draft.conversions, draft.notes
		confirm, conflict := core.NewSignal(cx, false), core.NewSignal(cx, false)
		problem := core.NewSignal(cx, "")
		close := func() { f.editing.Set(nil) }
		cx.Effect(func() {
			if draft.saved.Get() {
				close()
			}
		})
		latest := func() *protocol.BoardCard {
			if f.ActiveHostID.GetUntracked() == key.host && f.board().ID == key.board {
				for _, c := range f.cards() {
					if c.ID == key.card {
						return &c
					}
				}
			}
			return nil
		}
		submit := func(next *protocol.BoardPublication) {
			if busy.GetUntracked() {
				return
			}
			current := latest()
			if current == nil {
				conflict.Set(true)
				return
			}
			merged, ok := mergePublication(draft.base, next, current.Publication)
			if !ok {
				conflict.Set(true)
				return
			}
			f.setPlan(key, draft)
			busy.Set(true)
			f.Boards.EditPublication(*current, merged, func(ok bool) {
				busy.Set(false)
				if ok {
					f.setPlan(key, nil)
					draft.saved.Set(true)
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
				if draft.base != nil && raw == localPlan(draft.base) {
					p.PlannedAt = draft.base.PlannedAt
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
				motion.Input{TestID: "pub-" + id, Value: v.Get, OnChange: func(s string) {
					v.Set(s)
					problem.Set("")
					confirm.Set(false)
					conflict.Set(false)
					if draft.dirty() {
						f.setPlan(key, draft)
					} else {
						f.setPlan(key, nil)
					}
				}, Disabled: busy.Get, Multiline: multi, LabelFunc: name, PlaceholderFunc: func() string { return hint }, Style: core.Style{Height: core.Pt(height)}},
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
			core.Show{When: conflict.Get, Then: func(cx *core.Scope) core.Node {
				return theme.Textf(func() string { return locales.PubConflict(cx) }, 13, ui.Medium, colors.Danger)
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
				motion.Action{TestID: "pub-cancel", Variant: ui.ButtonOutline, Disabled: busy.Get, TextFunc: func() string {
					if conflict.Get() {
						return locales.FileReload(cx)
					}
					if draft.dirty() {
						return locales.ShellDiscard(cx)
					}
					return locales.ActionCancel(cx)
				}, OnPress: func() {
					f.setPlan(key, nil)
					if conflict.GetUntracked() {
						f.editing.Set(latest())
						return
					}
					close()
				}},
				motion.Action{TestID: "pub-save", Variant: ui.ButtonPrimary, Disabled: func() bool {
					return busy.Get() || conflict.Get() || strings.TrimSpace(channel.Get()) == "" || f.ConnStatus.Get() != "connected"
				}, TextFunc: func() string { return locales.ActionSave(cx) }, OnPress: save},
			}},
		}}
	})
}
