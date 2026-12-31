package flow

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/screens"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type lane struct {
	id    string
	label func(*core.Scope) string
	icon  func() *core.SVG
	color core.Color
}

const waiting = "attention"

var lanes = []lane{
	{string(protocol.BoardTodo), locales.FlowTodo, lucide.Circle, core.RGB(0x9399a8)},
	{string(protocol.BoardInProgress), locales.FlowDevelop, lucide.CircleDashed, core.RGB(0xd49c32)},
	{waiting, locales.FlowAttention, lucide.CircleAlert, core.RGB(0xe67a51)},
	{string(protocol.BoardInReview), locales.FlowReview, lucide.CircleDot, core.RGB(0x9080e5)},
	{string(protocol.BoardDone), locales.FlowDone, lucide.CircleCheck, core.RGB(0x36ae88)},
}

// A request for input is a view of the current session. It never rewrites a card's status.
func laneOf(c protocol.BoardCard, session *protocol.SessionSnapshot) string {
	if session != nil {
		c.NeedsYou = protocol.SessionNeedsInput(*session)
	}
	if c.Status != protocol.BoardDone && (c.NeedsYou || c.Error != "") {
		return waiting
	}
	return string(c.Status)
}

func matches(c protocol.BoardCard, q string) bool {
	if q == "" {
		return true
	}
	if p := c.Publication; p != nil && strings.Contains(strings.ToLower(p.Channel+" "+p.LiveURL+" "+p.Assets+" "+p.Notes), q) {
		return true
	}
	return strings.Contains(strings.ToLower(c.Title), q) || strings.Contains(strings.ToLower(c.Prompt), q) || strings.Contains(strings.ToLower(c.Provider), q) || c.Issue != nil && strings.Contains(strings.ToLower(c.Issue.Ref()), q)
}

func (f *flow) overview(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	ready := func() bool { return f.board().ID != "" && f.ConnStatus.Get() == "connected" }
	available := func() bool { return f.ServerInfo.Get().Features.BoardPublication }
	publishing := func() bool { return available() && f.publishing.Get() }
	search := func() string {
		if publishing() {
			return locales.PubFind(cx)
		}
		return locales.FlowSearch(cx)
	}
	q := core.NewMemo(cx, func() string { return strings.ToLower(strings.TrimSpace(f.query.Get())) })
	filtered := core.NewMemoFunc(cx, func() []protocol.BoardCard {
		all := f.cards()
		if q.Get() == "" {
			return all
		}
		var out []protocol.BoardCard
		for _, c := range all {
			if matches(c, q.Get()) {
				out = append(out, c)
			}
		}
		return out
	}, equalCards)
	// Use the same live session state for counts and columns. Publication planning only shares the text search.
	grouped := core.NewMemoFunc(cx, func() map[string][]protocol.BoardCard {
		groups := make(map[string][]protocol.BoardCard, len(lanes))
		for _, c := range filtered.Get() {
			id := laneOf(c, f.Session(c.SessionID))
			groups[id] = append(groups[id], c)
		}
		return groups
	}, nil)
	columns := []core.Node{}
	for _, l := range lanes {
		columns = append(columns, core.Show{
			When: func() bool { return f.lane.Get() == "" || f.lane.Get() == l.id },
			Then: func(cx *core.Scope) core.Node {
				return f.column(cx, l, func() []protocol.BoardCard { return grouped.Get()[l.id] })
			},
		})
	}
	return core.View{Style: ui.FillRest, Children: []core.Node{
		core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Padding: core.Symmetric(14, 22), Gap: 12}, Children: []core.Node{

			core.View{Style: ui.FillRest, Children: []core.Node{screens.FleetBoardHeader(cx, f.AppState)}},
			motion.IconButton{TestID: "flow-project", LabelFunc: func() string { return locales.FlowProjects(cx) }, Icon: lucide.FolderPlus, Size: 30, OnPress: func() { f.Shell.AddProjectOpen.Set(true) }},
		}},
		divider(cx),
		core.Show{When: func() bool { return len(f.Projects.Get()) > 0 }, Then: func(cx *core.Scope) core.Node {
			return core.View{Style: ui.FillRest, Children: []core.Node{
				core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Padding: core.Symmetric(16, 22), Gap: 10}, Children: []core.Node{
					core.Show{When: available, Then: func(cx *core.Scope) core.Node {
						return motion.Tabs[bool]{TestID: "flow-view", OptionsFunc: func() []ui.Option[bool] {
							return []ui.Option[bool]{
								{Value: false, Label: locales.FlowTasks(cx), TestID: "flow-tasks"},
								{Value: true, Label: locales.PubAgenda(cx), TestID: "publishing"},
							}
						}, Value: f.publishing.Get, OnChange: f.publishing.Set}
					}, Else: func(cx *core.Scope) core.Node {
						return theme.Textf(func() string { return locales.FlowTasks(cx) }, 18, ui.Semibold, colors.Text)
					}},
					core.Show{When: func() bool { return !publishing() }, Then: func(cx *core.Scope) core.Node {
						return motion.Select[string]{
							TestID: "flow-lane-filter", Value: f.lane.Get, OnChange: f.lane.Set,
							LabelFunc: func() string { return locales.FlowTasks(cx) },
							Style:     core.Style{Width: core.Pt(146), FlexShrink: core.Shrink(1)},
							OptionsFunc: func() []ui.Option[string] {
								options := []ui.Option[string]{{TestID: "flow-only-all", Label: locales.FocusAll(cx) + "   " + strconv.Itoa(len(filtered.Get()))}}
								for _, l := range lanes {
									options = append(options, ui.Option[string]{TestID: "flow-only-" + l.id, Value: l.id, Label: l.label(cx) + "   " + strconv.Itoa(len(grouped.Get()[l.id]))})
								}
								return options
							},
						}
					}},
					core.View{Style: ui.FillRest},
					motion.Input{TestID: "flow-search", Value: f.query.Get, OnChange: f.query.Set, PlaceholderFunc: search, LabelFunc: search, Style: core.Style{Width: core.Pt(210), Height: core.Pt(32)}},
					core.Show{When: f.canPlan, Then: func(cx *core.Scope) core.Node {
						return motion.Action{TestID: "flow-plan", TextFunc: func() string { return locales.FlowPlan(cx) }, Icon: lucide.Sparkles, Variant: ui.ButtonOutline, Disabled: func() bool { return !ready() }, OnPress: func() { f.planning.Set(true) }}
					}},
					motion.Action{TestID: "flow-new", TextFunc: func() string { return locales.FlowNew(cx) }, Icon: lucide.Plus, Variant: ui.ButtonPrimary, Disabled: func() bool { return !ready() }, OnPress: func() { f.form.Set(&protocol.BoardCard{BoardID: f.board().ID}) }},
				}},
				core.Show{When: func() bool { return f.board().ID == "" && f.Boards.Unread(f.Boards.CurrentProjectID()) }, Then: func(cx *core.Scope) core.Node {
					return core.View{Style: core.Style{AlignItems: core.AlignCenter, Padding: core.All(16)}, Children: []core.Node{
						motion.Action{TestID: "flow-reload", TextFunc: func() string { return locales.FlowTryAgain(cx) }, Icon: lucide.RefreshCw, Variant: ui.ButtonOutline, OnPress: f.Boards.Refresh},
					}}
				}},
				core.Show{When: func() bool {
					if publishing() {
						return false
					}
					if id := f.lane.Get(); id != "" {
						return len(grouped.Get()[id]) == 0
					}
					return q.Get() != "" && len(filtered.Get()) == 0
				}, Then: func(cx *core.Scope) core.Node {
					return center(core.Text{TestID: "flow-no-matches", ContentFunc: func() string { return locales.FlowNoMatch(cx) }, Style: core.Style{FontSize: 15, FontWeight: ui.Medium}, StyleFunc: theme.Colored(colors.Muted)})
				}, Else: func(cx *core.Scope) core.Node {
					return core.Show{When: publishing, Then: func(cx *core.Scope) core.Node { return f.agenda(cx, filtered.Get) }, Else: func(*core.Scope) core.Node {
						return core.View{Style: core.Style{Direction: core.Row, FlexGrow: 1, MinHeight: core.Pt(0), Padding: core.Edges{Left: 16, Right: 16, Bottom: 16}, Gap: 12}, Children: columns}
					}}
				}},
			}}
		}, Else: func(cx *core.Scope) core.Node {
			return center(theme.Icon(lucide.Columns3, 32, colors.Accent), motion.Action{TestID: "flow-first-project", TextFunc: func() string { return locales.FlowProjects(cx) }, Icon: lucide.FolderPlus, OnPress: func() { f.Shell.AddProjectOpen.Set(true) }})
		}},
	}}
}

func equalCards(a, b []protocol.BoardCard) bool {
	return slices.EqualFunc(a, b, state.EqualBoardCard)
}

func center(nodes ...core.Node) core.Node {
	return core.View{Style: core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 16}, Children: nodes}
}
func divider(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{Style: core.Style{Height: core.Pt(1)}, StyleFunc: func() core.Style { return core.Style{Background: colors.Line()} }}
}

func (f *flow) column(cx *core.Scope, l lane, cards func() []protocol.BoardCard) core.Node {
	colors := ui.ColorsOf(cx)
	list := core.NewMemoFunc(cx, cards, equalCards)
	return core.View{TestID: "flow-lane-" + l.id, Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0), MinHeight: core.Pt(0), CornerRadius: 12, Padding: core.All(9), Gap: 8}, StyleFunc: func() core.Style { return core.Style{Background: colors.Inset()} }, Children: []core.Node{
		core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Height: core.Pt(32), Gap: 8, Padding: core.Symmetric(0, 5)}, Children: []core.Node{
			theme.Icon(l.icon, 15, func() core.Color { return l.color }),
			theme.Textf(func() string { return l.label(cx) }, 13, ui.Semibold, colors.Text),
			theme.Textf(func() string { return strconv.Itoa(len(list.Get())) }, 12, ui.Medium, colors.Muted),
		}},
		core.Scroll{Style: ui.FillRest, Children: []core.Node{
			core.View{Style: core.Style{Gap: 9}, Children: []core.Node{
				core.EachFunc(list.Get, func(c protocol.BoardCard) string { return c.ID }, state.EqualBoardCard, func(cx *core.Scope, item func() protocol.BoardCard, _ func() int) core.Node { return f.card(cx, item) }),
			}},
		}},
	}}
}

func (f *flow) provider(c protocol.BoardCard) string {
	if a := f.Session(c.SessionID); a != nil && a.Provider != "" {
		return a.Provider
	}
	return f.Boards.CardProvider(c.Provider, f.Boards.Inherited(f.board()).Provider).Provider
}

func (f *flow) card(cx *core.Scope, item func() protocol.BoardCard) core.Node {
	colors := ui.ColorsOf(cx)
	id := item().ID
	title := func() string { return item().Title }
	summary := func() string {
		c := item()
		return protocol.PreviewText(protocol.PlainMarkdown(cmp.Or(c.Error, c.Prompt, c.LastMessage)))
	}
	provider := core.NewMemo(cx, func() string { return f.provider(item()) })
	return core.View{TestID: "flow-card-" + id, Style: core.Style{CornerRadius: 9, BorderWidth: 1, Gap: 9, Padding: core.All(12), MinWidth: core.Pt(0)}, StyleFunc: func() core.Style {
		return core.Style{Background: colors.Surface(), BorderColor: colors.Line(), Hover: &core.Style{BorderColor: colors.Muted()}}
	}, Children: []core.Node{
		motion.Button{TestID: "flow-open-" + id, LabelFunc: title, Style: core.Style{Gap: 7, MinWidth: core.Pt(0)}, OnPress: func(core.PressEvent) { f.open(item()) }, Children: []core.Node{
			core.Text{ContentFunc: title, MaxLines: 3, Style: core.Style{FontSize: 14, FontWeight: ui.Semibold, LineHeight: 20}, StyleFunc: theme.Colored(colors.Text)},
			core.Show{When: func() bool { return summary() != "" && summary() != title() }, Then: func(cx *core.Scope) core.Node {
				return core.Text{ContentFunc: summary, MaxLines: 2, Style: core.Style{FontSize: 12, LineHeight: 18}, StyleFunc: func() core.Style {
					if item().Error != "" {
						return core.Style{Color: colors.Danger()}
					}
					return core.Style{Color: colors.Muted()}
				}}
			}},
		}},
		core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 5, MinWidth: core.Pt(0)}, Children: []core.Node{
			core.Dynamic(func(cx *core.Scope) core.Node {
				p := provider.Get()
				if p == "" {
					return theme.Icon(lucide.Bot, 15, colors.Muted)
				}
				return theme.ProviderMark{Provider: p, Extends: f.ProviderExtends(p), Size: 15}
			}),
			core.Text{ContentFunc: func() string {
				c := item()
				if c.Error != "" {
					return locales.FlowFailed(cx)
				}
				if c.Issue != nil {
					return c.Issue.Ref()
				}
				if f.Boards.Starting(c) {
					return locales.BoardCardStarting(cx)
				}
				if c.ByHand && !c.Started() {
					return locales.BoardCardByHand(cx)
				}
				if session := f.Session(c.SessionID); session != nil {
					if id := session.Labels["kaji.bot_id"]; id != "" {
						for _, bot := range f.Bots.Bots.Get() {
							if bot.ID == id {
								return bot.Name
							}
						}
					}
					return cmp.Or(session.Model, session.Provider)
				}
				if c.Provider != "" && c.Provider != f.board().Provider {
					return cmp.Or(c.Model, c.Provider)
				}
				return cmp.Or(c.Model, f.board().Model, provider.Get())
			}, MaxLines: 1, Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), FontSize: 11.5}, StyleFunc: theme.Colored(colors.Muted)},
			core.Show{When: func() bool {
				return item().Status == protocol.BoardTodo && !item().Started() || f.Boards.CanStartAgain(item())
			}, Then: func(cx *core.Scope) core.Node {
				return motion.Action{TestID: "flow-start-" + id, TextFunc: func() string {
					if item().Started() {
						return locales.BoardCardStartAgain(cx)
					}
					return locales.BoardCardStart(cx)
				}, Icon: lucide.Play, Variant: ui.ButtonOutline, Size: ui.SizeSmall, OnPress: func() { f.Boards.Start(id) }}
			}, Else: func(cx *core.Scope) core.Node {
				return motion.IconButton{TestID: "flow-inspect-" + id, Icon: lucide.ArrowUpRight, LabelFunc: title, Size: 24, OnPress: func() { f.open(item()) }}
			}},
		}},
	}}
}
