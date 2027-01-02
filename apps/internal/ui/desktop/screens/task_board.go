package screens

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/base/dragdrop"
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

// taskColumnLeast is the narrowest a column gets beside the others. A window without room for all five shows one of them.
const taskColumnLeast core.Points = 176

// tasksPage is what the parts of the task board share.
type tasksPage struct {
	app    *state.AppState
	board  *state.TaskBoardState
	colors ui.Colors
	// single is whether the window shows one column at a time.
	single func() bool
}

// TaskBoardScreen is the task board of the fleet: five columns, and the task that is open over them.
func TaskBoardScreen(cx *core.Scope, app *state.AppState) core.Node {
	width := core.NewSignal(cx, core.Points(0))
	least := core.Points(len(protocol.TaskColumns))*(taskColumnLeast+8) + 24
	single := core.NewMemo(cx, func() bool { return width.Get() > 0 && width.Get() < least })
	p := &tasksPage{app: app, board: app.TaskBoard, colors: ui.ColorsOf(cx), single: single.Get}
	p.board.Follow(cx)
	p.board.OfferUndo = true
	cx.Cleanup(func() { p.board.Select(false) })
	return core.View{TestID: "screen-task-board", OnLayout: func(b core.Bounds) { width.Set(b.Size.Width) },
		Style:     core.Style{FlexGrow: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0)},
		StyleFunc: theme.Filled(p.colors.Background),
		Children: []core.Node{
			screens.ScreenHeader(cx, app, lucide.SquareKanban, func() string { return locales.TaskBoardTitle(cx) }, p.actions(cx)),
			core.Show{When: func() bool { return p.board.Failed.Get() != "" }, Then: func(cx *core.Scope) core.Node {
				return p.fault("task-board-failed", p.board.Failed.Get, core.Style{Padding: core.Symmetric(8, 14)})
			}},
			core.Show{When: p.board.Loaded.Get, Then: p.columns, Else: p.blank},
			p.editor(cx),
		}}
}

// actions are the counts of what needs somebody, each of which shows only those tasks when it is pressed, and New task.
func (p *tasksPage) actions(cx *core.Scope) core.Node {
	count := func(id, reason string, label func(*core.Scope) string) core.Node {
		n := func() int { return p.board.Board.Get().Attention[reason] }
		only := p.board.FilterAttention
		return core.Show{When: func() bool { return n() > 0 || only.Get() == reason }, Then: func(cx *core.Scope) core.Node {
			return p.count(cx, id, func() string { return label(cx) + " " + strconv.Itoa(n()) }, func() core.Color { return p.attentionColor(cx, reason) }, func() bool { return only.Get() == reason }, func(on bool) {
				if on {
					only.Set(reason)
				} else {
					only.Set("")
				}
			})
		}}
	}
	return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6}, Children: []core.Node{
		count("failed", protocol.TaskAttentionFailed, locales.TaskBoardFailed),
		count("blocked", protocol.TaskAttentionBlocked, locales.TaskBoardBlocked),
		count("needs-input", protocol.TaskAttentionNeedsInput, locales.TaskBoardNeedsInput),
		core.Show{When: func() bool { return p.board.Overdue() > 0 || p.board.FilterOverdue.Get() }, Then: func(cx *core.Scope) core.Node {
			return p.count(cx, "overdue", func() string { return locales.TaskBoardOverdue(cx) + " " + strconv.Itoa(p.board.Overdue()) }, func() core.Color { return theme.TextDanger(cx.Dark()) }, p.board.FilterOverdue.Get, p.board.FilterOverdue.Set)
		}},
		core.Show{When: p.board.Loaded.Get, Then: func(cx *core.Scope) core.Node {
			return motion.Action{TestID: "task-board-new", TextFunc: func() string { return locales.TaskBoardNew(cx) }, Icon: lucide.Plus, Variant: ui.ButtonPrimary, Size: ui.SizeSmall, OnPress: p.board.New}
		}},
	}}
}

// count is a number of tasks that shows only those while it is on.
func (p *tasksPage) count(cx *core.Scope, id string, text func() string, color func() core.Color, on func() bool, set func(bool)) core.Node {
	return motion.Button{TestID: "task-board-count-" + id, LabelFunc: text, Selected: on, OnPress: func(core.PressEvent) { set(!core.Untracked(cx, on)) },
		Style: core.Style{Padding: core.Symmetric(4, 7), CornerRadius: 7},
		StyleFunc: func() core.Style {
			if on() {
				return core.Style{Background: p.colors.Now().Selection}
			}
			return core.Style{}
		},
		Children: []core.Node{core.Text{ContentFunc: text, Style: core.Style{FontSize: 12, FontWeight: ui.Medium}, StyleFunc: theme.Colored(color)}},
	}
}

// waitsColor is the colour of TaskStateLine.
func (p *tasksPage) waitsColor(cx *core.Scope, t protocol.TaskRecord) core.Color {
	if _, rejected := t.Rejection(); rejected {
		return theme.TextWarning(cx.Dark())
	}
	return p.attentionColor(cx, state.TaskAttention(t))
}

func (p *tasksPage) attentionColor(cx *core.Scope, reason string) core.Color {
	if reason == protocol.TaskAttentionFailed {
		return theme.TextDanger(cx.Dark())
	}
	return theme.TextWarning(cx.Dark())
}

// blank says why there is no board yet.
func (p *tasksPage) blank(cx *core.Scope) core.Node {
	text := func() string {
		switch {
		case !p.app.Connected():
			return locales.TaskBoardNotConnected(cx)
		case !p.board.Has():
			return locales.TaskBoardUnsupported(cx)
		}
		return locales.TaskBoardReading(cx)
	}
	return core.View{TestID: "task-board-blank", Style: core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 8, Padding: core.All(24)}, Children: []core.Node{
		theme.Icon(lucide.SquareKanban, 22, p.colors.Faint),
		core.Text{ContentFunc: text, Style: core.Style{FontSize: 13.5, TextAlign: core.TextAlignCenter}, StyleFunc: theme.Colored(p.colors.Muted)},
	}}
}

func (p *tasksPage) columns(cx *core.Scope) core.Node {
	all := make([]core.Node, len(protocol.TaskColumns))
	for i, name := range protocol.TaskColumns {
		all[i] = core.Show{When: func() bool { return !p.single() || p.board.Column.Get() == name }, Then: func(cx *core.Scope) core.Node { return p.column(cx, name) }}
	}
	return core.View{Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), Padding: core.Edges{Top: 10, Left: 12, Right: 12, Bottom: 12}, Gap: 8}, Children: []core.Node{
		p.filters(cx),
		core.Show{When: func() bool { return len(p.board.Missing()) > 0 }, Then: func(cx *core.Scope) core.Node {
			return core.Text{TestID: "task-board-missing", Role: core.RoleStatus, ContentFunc: func() string { return locales.TaskBoardMissing(cx, strings.Join(p.board.Missing(), ", ")) }, MaxLines: 2, Style: core.Style{FontSize: 12, FlexShrink: core.NoShrink}, StyleFunc: func() core.Style { return core.Style{Color: theme.TextWarning(cx.Dark())} }}
		}},
		core.Show{When: p.single, Then: p.switcher},
		dragdrop.Area{Children: []core.Node{
			core.View{Style: core.Style{Direction: core.Row, FlexGrow: 1, MinHeight: core.Pt(0), Gap: 8}, Children: all},
		}},
		core.Show{When: p.board.Selection.On.Get, Then: p.selection},
	}}
}

// filters narrows the board to what somebody looks for. A field that no task has is not offered.
func (p *tasksPage) filters(cx *core.Scope) core.Node {
	b := p.board
	choice := func(id string, name func(*core.Scope) string, value *core.Signal[string], options func() []ui.Option[string]) core.Node {
		return core.Show{When: func() bool { return len(options()) > 0 || value.Get() != "" }, Then: func(cx *core.Scope) core.Node {
			return motion.Select[string]{TestID: id, LabelFunc: func() string { return name(cx) }, Value: value.Get, OnChange: value.Set, OptionsFunc: func() []ui.Option[string] {
				return state.TaskOptions(name(cx)+": "+locales.TaskBoardFilterAll(cx), value.Get(), options())
			}}
		}}
	}
	search := func() string { return locales.TaskBoardSearch(cx) }
	return core.View{TestID: "task-board-filters", Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Wrap: core.Wrap, Gap: 6, FlexShrink: core.NoShrink}, Children: []core.Node{
		motion.Input{TestID: "task-filter-search", Value: b.FilterSearch.Get, OnChange: b.FilterSearch.Set, LabelFunc: search, PlaceholderFunc: search, Style: core.Style{Width: core.Pt(250), Height: core.Pt(28)}},
		choice("task-filter-repo", locales.TaskBoardRepository, b.FilterRepo, b.RepoOptions),
		choice("task-filter-host", locales.TaskBoardHost, b.FilterHost, b.TaskHostOptions),
		core.Show{When: func() bool { return b.HasPriorities() || b.FilterPriority.Get() != "" }, Then: func(cx *core.Scope) core.Node {
			return motion.Select[string]{TestID: "task-filter-priority", LabelFunc: func() string { return locales.TaskBoardPriority(cx) }, Value: b.FilterPriority.Get, OnChange: b.FilterPriority.Set, OptionsFunc: func() []ui.Option[string] {
				return state.TaskPriorityOptions(cx, locales.TaskBoardPriority(cx)+": "+locales.TaskBoardFilterAll(cx))
			}}
		}},
		choice("task-filter-assignee", locales.TaskBoardAssignee, b.FilterAssignee, b.AssigneeOptions),
		choice("task-filter-label", locales.TaskBoardLabel, b.FilterLabel, b.LabelOptions),
		core.Show{When: b.HasFilters, Then: func(cx *core.Scope) core.Node {
			return motion.Action{TestID: "task-filter-clear", TextFunc: func() string { return locales.TaskBoardClearFilters(cx) }, Size: ui.SizeSmall, Variant: ui.ButtonGhost, OnPress: b.ClearFilters}
		}},
		core.View{Style: core.Style{FlexGrow: 1}},
		core.Show{When: func() bool { return !b.Selection.On.Get() }, Then: func(cx *core.Scope) core.Node {
			return motion.Action{TestID: "task-board-select", TextFunc: func() string { return locales.TaskBoardSelect(cx) }, Icon: lucide.ListChecks, Size: ui.SizeSmall, Variant: ui.ButtonGhost, OnPress: func() { b.Select(true) }}
		}},
	}}
}

// switcher picks the column of a narrow window.
func (p *tasksPage) switcher(cx *core.Scope) core.Node {
	var tabs []core.Node
	for _, name := range protocol.TaskColumns {
		label := func() string { return state.TaskColumnLabel(cx, name) + " " + strconv.Itoa(p.board.Count(name)) }
		on := func() bool { return p.board.Column.Get() == name }
		tabs = append(tabs, motion.Button{TestID: "task-board-tab-" + name, Role: core.RoleTab, LabelFunc: label, Selected: on, OnPress: func(core.PressEvent) { p.board.Column.Set(name) },
			Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), AlignItems: core.AlignCenter, Padding: core.Symmetric(5, 4), CornerRadius: 7},
			StyleFunc: func() core.Style {
				if on() {
					return core.Style{Background: p.colors.Now().Selection}
				}
				return core.Style{}
			},
			Children: []core.Node{core.Text{ContentFunc: label, MaxLines: 1, Style: core.Style{FontSize: 12, FontWeight: ui.Medium}, StyleFunc: func() core.Style {
				if p.board.ColumnWaits(name) {
					return core.Style{Color: theme.TextWarning(cx.Dark())}
				}
				if on() {
					return core.Style{Color: p.colors.Text()}
				}
				return core.Style{Color: p.colors.Muted()}
			}}},
		})
	}
	return core.View{TestID: "task-board-tabs", Role: core.RoleTabList, Style: core.Style{Direction: core.Row, Gap: 2, Padding: core.All(3), CornerRadius: 9, FlexShrink: core.NoShrink}, StyleFunc: theme.Filled(p.colors.Inset), Children: tabs}
}

func (p *tasksPage) column(cx *core.Scope, name string) core.Node {
	over := core.NewSignal(cx, false)
	tasks := func() []protocol.TaskRecord { return p.board.Tasks(name) }
	hidden := func() int { return p.board.Count(name) - len(tasks()) }
	return dragdrop.Target{
		Accept: func(data any) bool {
			t, ok := data.(protocol.TaskRecord)
			return ok && t.Card != nil && t.Card.Column != name
		},
		OnEnter: func(dragdrop.Event) { over.Set(true) },
		OnLeave: func(dragdrop.Event) { over.Set(false) },
		OnDrop: func(ev dragdrop.Event) {
			if t, ok := ev.Data.(protocol.TaskRecord); ok {
				p.board.Move(t, name)
			}
		},
		View: core.View{TestID: "task-column-" + name,
			Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0), MinHeight: core.Pt(0), CornerRadius: 10, BorderWidth: 1, Padding: core.Edges{Top: 7}, Gap: 8},
			StyleFunc: func() core.Style {
				border := p.colors.Line()
				if over.Get() {
					border = p.colors.Accent()
				}
				return core.Style{Background: p.colors.Inset(), BorderColor: border}
			},
			Children: []core.Node{
				core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, MinHeight: core.Pt(24), Padding: core.Symmetric(0, 10), FlexShrink: core.NoShrink}, Children: []core.Node{
					core.View{Style: core.Style{Width: core.Pt(8), Height: core.Pt(8), CornerRadius: 4}, StyleFunc: func() core.Style { return core.Style{Background: taskColumnColor(cx, p.colors, name)} }},
					theme.Textf(func() string { return state.TaskColumnLabel(cx, name) }, 12.5, ui.Semibold, p.colors.Text),
					core.Text{TestID: "task-count-" + name, ContentFunc: func() string { return strconv.Itoa(p.board.Count(name)) }, Style: core.Style{FontSize: 12, FontWeight: ui.Medium}, StyleFunc: theme.Colored(p.colors.Muted)},
					core.View{Style: core.Style{FlexGrow: 1}},
					core.Show{When: func() bool { return p.board.Selection.On.Get() && len(tasks()) > 0 }, Then: func(cx *core.Scope) core.Node {
						return motion.Checkbox{TestID: "task-pick-all-" + name, LabelFunc: func() string { return locales.ShellSelectAll(cx) + ", " + state.TaskColumnLabel(cx, name) }, Checked: func() bool { return p.board.PickedAll(name) }, Disabled: p.board.Selection.Busy, OnChange: func(on bool) { p.board.PickAll(name, on) }}
					}},
				}},
				core.Scroll{Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)}, Children: []core.Node{
					core.View{Style: core.Style{Gap: 6, Padding: core.Edges{Left: 8, Right: 8, Bottom: 10}}, Children: []core.Node{
						core.Each(tasks, taskKey, func(cx *core.Scope, item func() protocol.TaskRecord, _ func() int) core.Node { return p.card(cx, item) }),
						core.Show{When: func() bool { return p.board.Count(name) == 0 }, Then: func(cx *core.Scope) core.Node {
							return core.Text{TestID: "task-empty-" + name, ContentFunc: func() string {
								if p.board.HasFilters() {
									return locales.TaskBoardNoMatch(cx)
								}
								return locales.TaskBoardEmpty(cx)
							}, Style: core.Style{FontSize: 12, Padding: core.Symmetric(6, 2)}, StyleFunc: theme.Colored(p.colors.Faint)}
						}},
						core.Show{When: func() bool { return hidden() > 0 }, Then: func(cx *core.Scope) core.Node {
							return motion.Action{TestID: "task-more-" + name, TextFunc: func() string { return locales.TaskBoardMore(cx, hidden()) }, Variant: ui.ButtonGhost, Size: ui.SizeSmall, OnPress: func() { p.board.More(name) }}
						}},
					}},
				}},
			}},
	}
}

// taskKey tells the tasks of the board apart. A task that was sent to another host has a record on both.
func taskKey(t protocol.TaskRecord) string { return t.ID + "@" + t.ServerID }

func taskColumnColor(cx *core.Scope, colors ui.Colors, column string) core.Color {
	switch column {
	case protocol.TaskColumnDoing:
		return theme.DotRunning(cx.Dark())
	case protocol.TaskColumnReview:
		return theme.DotWarning(cx.Dark())
	case protocol.TaskColumnDone:
		return theme.DotSuccess(cx.Dark())
	}
	return colors.Muted()
}

// card is a task in its column. It opens on a press, or is picked by it while tasks are selected, and can be dragged to another column.
func (p *tasksPage) card(cx *core.Scope, item func() protocol.TaskRecord) core.Node {
	id := item().ID
	picking := p.board.Selection.On.Get
	picked := func() bool { return picking() && p.board.Picked(id) }
	title := func() string { return state.TaskTitle(cx, item()) }
	meta := func() string { return state.TaskMetaLine(cx, item()) }
	waits := func() string { return state.TaskStateLine(cx, item()) }
	place := func() string { return state.TaskPlace(item()) }
	step := func() string {
		if t := item(); t.Status == protocol.TaskRunning && t.Progress != nil && waits() == "" {
			return t.Progress.Step
		}
		return ""
	}
	line := func(id string, text func() string, lines int, color func() core.Color) core.Node {
		return core.Show{When: func() bool { return text() != "" }, Then: func(*core.Scope) core.Node {
			return core.Text{TestID: id, ContentFunc: text, MaxLines: lines, Style: core.Style{FontSize: 12}, StyleFunc: theme.Colored(color)}
		}}
	}
	return dragdrop.Source{
		Data: func() any { return item() },
		Preview: func(any) core.Node {
			return core.View{Style: core.Style{Padding: core.Symmetric(6, 10), CornerRadius: 8, BorderWidth: 1, MaxWidth: core.Pt(260)}, StyleFunc: func() core.Style {
				return core.Style{Background: p.colors.Surface(), BorderColor: p.colors.Accent()}
			}, Children: []core.Node{core.Text{ContentFunc: title, MaxLines: 1, Style: core.Style{FontSize: 12.5, FontWeight: ui.Medium}, StyleFunc: theme.Colored(p.colors.Text)}}}
		},
		View: core.View{Children: []core.Node{
			motion.Button{TestID: "task-card-" + id, Selected: picked, OnPress: func(core.PressEvent) {
				if core.Untracked(cx, picking) {
					if !core.Untracked(cx, p.board.Selection.Busy) {
						p.board.Pick(id)
					}
					return
				}
				p.board.Show(core.Untracked(cx, item))
			},
				LabelFunc: func() string {
					return strings.Join(slices.DeleteFunc([]string{title(), meta(), waits(), place()}, func(s string) bool { return s == "" }), ", ")
				},
				Style: core.Style{Padding: core.All(9), CornerRadius: 8, BorderWidth: 1, Gap: 4, AlignItems: core.AlignStretch},
				StyleFunc: func() core.Style {
					border := p.colors.Line()
					if a := state.TaskAttention(item()); a != "" {
						border = p.attentionColor(cx, a)
					} else if t := item(); t.IsOverdue(time.Now()) {
						border = theme.TextDanger(cx.Dark())
					}
					if picked() {
						return core.Style{Background: p.colors.Now().Selection, BorderColor: p.colors.Accent()}
					}
					return core.Style{Background: p.colors.Surface(), BorderColor: border}
				},
				Children: []core.Node{
					core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignStart, Gap: 6}, Children: []core.Node{
						core.Show{When: picking, Then: func(*core.Scope) core.Node {
							return core.Show{When: picked, Then: func(*core.Scope) core.Node { return theme.Icon(lucide.CircleCheck, 15, p.colors.Accent) }, Else: func(*core.Scope) core.Node { return theme.Icon(lucide.Circle, 15, p.colors.Faint) }}
						}},
						core.Text{ContentFunc: title, MaxLines: 3, Style: core.Style{FontSize: 13, FontWeight: ui.Medium, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, StyleFunc: theme.Colored(p.colors.Text)},
					}},
					line("task-meta-"+id, meta, 2, func() core.Color {
						if t := item(); t.IsOverdue(time.Now()) || (t.Card != nil && t.Card.Priority == protocol.TaskPriorityUrgent) {
							return theme.TextDanger(cx.Dark())
						}
						return p.colors.Muted()
					}),
					line("task-waits-"+id, waits, 3, func() core.Color { return p.waitsColor(cx, item()) }),
					line("task-step-"+id, step, 1, p.colors.Muted),
					line("task-place-"+id, place, 2, p.colors.Muted),
				}},
		}},
	}
}

// fault is why something was refused or could not be read.
func (p *tasksPage) fault(id string, text func() string, style core.Style) core.Node {
	return core.Text{TestID: id, Role: core.RoleStatus, LiveRegion: core.LiveRegionAssertive, ContentFunc: text, Style: core.Style{FontSize: 12.5}.Merge(style), StyleFunc: theme.Colored(p.colors.Danger)}
}

// editor is the open task over the board: what it is, where it stands, what it is linked to, and what shows that it is done.
func (p *tasksPage) editor(cx *core.Scope) core.Node {
	b, f := p.board, p.board.Form
	isNew := func() bool { return f.ID.Get() == "" }
	acceptable := func() bool {
		t, ok := b.Current()
		return ok && t.Card != nil && t.Card.Column != protocol.TaskColumnDone
	}
	rejectable := func() bool {
		t, ok := b.Current()
		return ok && t.Card != nil && (t.Card.Column == protocol.TaskColumnReview || t.Card.Column == protocol.TaskColumnDone)
	}
	return motion.Dialog{
		TestID:       "task-editor",
		Open:         f.Open.Get,
		OnOpenChange: func(open bool, _ base.Reason) { b.Close() },
		TitleFunc: func() string {
			if isNew() {
				return locales.TaskBoardNew(cx)
			}
			return locales.TaskBoardEdit(cx)
		},
		StyleFunc: func() core.Style {
			if w := cx.Env().Window().Width; w > 0 && w >= theme.CompactBreakpoint {
				return core.Style{Width: core.Pt(min(640, w-40))}
			}
			return core.Style{}
		},
		Children: []core.Node{
			core.Scroll{Style: core.Style{MaxHeight: core.Pct(100), FlexShrink: core.Shrink(1), MinHeight: core.Pt(0)}, Children: []core.Node{
				core.View{Style: core.Style{Gap: 12, Padding: core.Symmetric(2, 2)}, Children: []core.Node{
					core.Show{When: isNew, Then: func(cx *core.Scope) core.Node {
						return core.View{Style: core.Style{Gap: 4}, Children: []core.Node{
							theme.Textf(func() string { return locales.TaskBoardMove(cx) }, 12, ui.Medium, p.colors.Muted),
							motion.Select[string]{TestID: "task-new-column", LabelFunc: func() string { return locales.TaskBoardMove(cx) }, Value: f.Column.Get, OnChange: f.Column.Set, OptionsFunc: func() []ui.Option[string] { return state.TaskNewColumnOptions(cx) }},
						}}
					}},
					core.Show{When: func() bool { return !isNew() }, Then: p.standing},
					p.field(cx, "task-title", locales.TaskBoardTaskTitle, f.Title, false),
					core.Show{When: func() bool { return p.prompt() != "" }, Then: func(cx *core.Scope) core.Node {
						return core.View{Style: core.Style{Gap: 4}, Children: []core.Node{
							theme.Textf(func() string { return locales.BoardCardPrompt(cx) }, 12, ui.Medium, p.colors.Muted),
							core.Text{TestID: "task-editor-prompt", ContentFunc: p.prompt, Style: core.Style{FontSize: 13}, StyleFunc: theme.Colored(p.colors.Text)},
						}}
					}},
					p.field(cx, "task-body", locales.TaskBoardBody, f.Body, true),
					p.details(cx),
					core.Show{When: func() bool { t, _ := b.Current(); return t.SessionID == "" }, Then: p.meantFor},
					p.field(cx, "task-issues", locales.TaskBoardIssues, f.Issues, false),
					p.field(cx, "task-pull-requests", locales.TaskBoardPullRequests, f.PullRequests, false),
					core.Show{When: func() bool { return !isNew() }, Then: func(cx *core.Scope) core.Node {
						return core.Group{
							p.field(cx, "task-blocked", locales.TaskBoardBlockedBy, f.Blocked, false),
							p.field(cx, "task-failure", locales.TaskBoardFailureReason, f.FailureReason, false),
							core.Show{When: func() bool { t, _ := b.Current(); return t.SessionID == "" }, Then: func(cx *core.Scope) core.Node {
								return p.field(cx, "task-session", locales.TaskBoardSession, f.Session, false)
							}},
							p.evidence(cx),
							core.Show{When: rejectable, Then: func(cx *core.Scope) core.Node {
								return p.field(cx, "task-reject-note", locales.TaskBoardRejectNote, f.RejectNote, false)
							}},
						}
					}},
				}},
			}},
			core.Show{When: func() bool { return f.Failed.Get() != "" }, Then: func(*core.Scope) core.Node {
				return p.fault("task-editor-failed", f.Failed.Get, core.Style{})
			}},
		},
		Footer: []core.Node{
			motion.Action{TestID: "task-cancel", TextFunc: func() string { return locales.ActionCancel(cx) }, Variant: ui.ButtonSecondary, OnPress: b.Close},
			core.Show{When: rejectable, Then: func(cx *core.Scope) core.Node {
				return motion.Action{TestID: "task-reject", TextFunc: func() string { return locales.TaskBoardReject(cx) }, Icon: lucide.RotateCcw, Variant: ui.ButtonOutline, Disabled: f.Busy.Get, OnPress: b.RejectCurrent}
			}},
			core.Show{When: acceptable, Then: func(cx *core.Scope) core.Node {
				return motion.Action{TestID: "task-accept", TextFunc: func() string { return locales.TaskBoardAccept(cx) }, Icon: lucide.Check, Variant: ui.ButtonOutline, Disabled: f.Busy.Get, OnPress: func() { b.MoveCurrent(protocol.TaskColumnDone) }}
			}},
			motion.Action{TestID: "task-save", TextFunc: func() string { return locales.ActionSave(cx) }, Variant: ui.ButtonPrimary, Busy: f.Busy.Get, OnPress: b.Save},
		},
	}
}

// prompt is what the session of the open task was told, unless somebody described the task or its title says all of it.
func (p *tasksPage) prompt() string {
	t, _ := p.board.Current()
	if t.Card != nil && t.Card.Body != "" || t.Prompt == t.Title {
		return ""
	}
	return t.Prompt
}

// details edits priority, assignee, due date and labels.
func (p *tasksPage) details(cx *core.Scope) core.Node {
	f := p.board.Form
	return core.Group{
		core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 10}, Children: []core.Node{
			core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(160), Gap: 4}, Children: []core.Node{
				theme.Textf(func() string { return locales.TaskBoardPriority(cx) }, 12, ui.Medium, p.colors.Muted),
				motion.Select[string]{TestID: "task-priority", LabelFunc: func() string { return locales.TaskBoardPriority(cx) }, Value: f.Priority.Get, OnChange: f.Priority.Set, Style: core.Style{Width: core.Pct(100)}, OptionsFunc: func() []ui.Option[string] {
					return state.TaskPriorityOptions(cx, locales.TaskBoardNoPriority(cx))
				}},
			}},
			core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(160)}, Children: []core.Node{
				p.field(cx, "task-assignee", locales.TaskBoardAssignee, f.Assignee, false),
			}},
		}},
		core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 10}, Children: []core.Node{
			core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(180)}, Children: []core.Node{
				p.field(cx, "task-due", locales.TaskBoardDueAt, f.DueAt, false),
			}},
			core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(180)}, Children: []core.Node{
				p.field(cx, "task-labels", locales.TaskBoardLabels, f.Labels, false),
			}},
		}},
	}
}

// standing says where the open task is and what it waits for, moves it, and leads to its session and its links.
func (p *tasksPage) standing(cx *core.Scope) core.Node {
	b := p.board
	task := func() protocol.TaskRecord { t, _ := b.Current(); return t }
	waits := func() string { return state.TaskAttentionLabel(cx, task()) }
	acceptance := func() string { return state.TaskAcceptanceLabel(cx, task()) }
	sessionErr := func() string {
		t := task()
		if t.Failure == "" {
			return ""
		}
		return locales.TaskBoardSessionError(cx) + ": " + t.Failure
	}
	link := func(id string, icon func() *core.SVG, text func() string, url string) core.Node {
		return motion.Action{TestID: id, TextFunc: text, Icon: icon, Variant: ui.ButtonGhost, Size: ui.SizeSmall, OnPress: func() { cx.OpenURL(url, nil) }}
	}
	return core.View{Style: core.Style{Gap: 8}, Children: []core.Node{
		core.Show{When: func() bool { return waits() != "" }, Then: func(cx *core.Scope) core.Node {
			return core.Text{TestID: "task-editor-waits", ContentFunc: waits, Style: core.Style{FontSize: 13, FontWeight: ui.Medium}, StyleFunc: func() core.Style { return core.Style{Color: p.attentionColor(cx, state.TaskAttention(task()))} }}
		}},
		core.Show{When: func() bool { return sessionErr() != "" }, Then: func(cx *core.Scope) core.Node {
			return core.Text{TestID: "task-editor-session-error", ContentFunc: sessionErr, Style: core.Style{FontSize: 12}, StyleFunc: func() core.Style { return core.Style{Color: theme.TextDanger(cx.Dark())} }}
		}},
		core.Show{When: func() bool { return acceptance() != "" }, Then: func(cx *core.Scope) core.Node {
			return core.Text{TestID: "task-editor-acceptance", ContentFunc: acceptance, Style: core.Style{FontSize: 12, FontWeight: ui.Medium}, StyleFunc: func() core.Style {
				if a := task().Acceptance; a != nil && a.Status == protocol.TaskRejected {
					return core.Style{Color: theme.TextWarning(cx.Dark())}
				}
				return core.Style{Color: p.colors.Muted()}
			}}
		}},
		core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Wrap: core.Wrap, Gap: 6}, Children: []core.Node{
			motion.Select[string]{TestID: "task-column", LabelFunc: func() string { return locales.TaskBoardMoveTo(cx) }, OnChange: b.MoveCurrent,
				Value: func() string {
					if t := task(); t.Card != nil {
						return t.Card.Column
					}
					return ""
				},
				OptionsFunc: func() []ui.Option[string] {
					out := make([]ui.Option[string], 0, len(protocol.TaskColumns)+1)
					for _, c := range protocol.TaskColumns {
						out = append(out, ui.Option[string]{Value: c, Label: state.TaskColumnLabel(cx, c)})
					}
					out = append(out, ui.Option[string]{Value: protocol.TaskColumnNone, Label: state.TaskColumnLabel(cx, protocol.TaskColumnNone)})
					return out
				}},
			core.Show{When: func() bool { return b.CanStart(task()) }, Then: func(cx *core.Scope) core.Node {
				return motion.Action{TestID: "task-start", TextFunc: func() string {
					if task().SessionID != "" {
						return locales.BoardCardStartAgain(cx)
					}
					return locales.BoardCardStart(cx)
				}, Icon: lucide.Play, Variant: ui.ButtonGhost, Size: ui.SizeSmall, Disabled: b.Form.Busy.Get, OnPress: b.StartCurrent}
			}},
			core.Show{When: func() bool { return task().SessionID != "" && b.TaskHostGone(cx, task()) == "" }, Then: func(cx *core.Scope) core.Node {
				return motion.Action{TestID: "task-open-session", TextFunc: func() string { return locales.TaskBoardOpenSession(cx) }, Icon: lucide.MessageSquare, Variant: ui.ButtonGhost, Size: ui.SizeSmall, OnPress: func() { b.OpenSession(core.Untracked(cx, task)) }}
			}},
			core.Each(func() []protocol.TaskPullRequest { return task().PullRequests }, func(pr protocol.TaskPullRequest) string { return pr.URL }, func(cx *core.Scope, item func() protocol.TaskPullRequest, i func() int) core.Node {
				return link("task-pr-"+strconv.Itoa(i()), lucide.GitPullRequest, func() string { return state.TaskPullRequestLabel(cx, item()) }, item().URL)
			}),
			core.Each(func() []string {
				if t := task(); t.Card != nil {
					return t.Card.Issues
				}
				return nil
			}, func(l string) string { return l }, func(cx *core.Scope, item func() string, i func() int) core.Node {
				return link("task-issue-"+strconv.Itoa(i()), lucide.CircleDot, func() string { return state.TaskLinkLabel("Issue", item()) }, item())
			}),
		}},
		core.Each(func() []protocol.TaskPullRequest {
			return slices.DeleteFunc(slices.Clone(task().PullRequests), func(p protocol.TaskPullRequest) bool { return p.Failure == "" })
		}, func(p protocol.TaskPullRequest) string { return p.URL }, func(cx *core.Scope, item func() protocol.TaskPullRequest, _ func() int) core.Node {
			return core.Text{TestID: "task-pr-failure-" + strconv.Itoa(item().Number), ContentFunc: func() string {
				return state.TaskLinkLabel("PR", item().URL) + ": " + state.TaskPullRequestFailure(cx, item())
			}, Style: core.Style{FontSize: 12}, StyleFunc: func() core.Style { return core.Style{Color: theme.TextWarning(cx.Dark())} }}
		}),
		core.Show{When: func() bool { return b.TaskHostGone(cx, task()) != "" }, Then: func(cx *core.Scope) core.Node {
			return core.Text{TestID: "task-editor-host-gone", ContentFunc: func() string { return b.TaskHostGone(cx, task()) }, Style: core.Style{FontSize: 12}, StyleFunc: func() core.Style { return core.Style{Color: theme.TextWarning(cx.Dark())} }}
		}},
		core.Show{When: func() bool { return task().SessionID != "" }, Then: func(*core.Scope) core.Node {
			return core.Text{TestID: "task-editor-place", ContentFunc: func() string { return state.TaskPlace(task()) }, MaxLines: 2, Style: core.Style{FontSize: 12}, StyleFunc: theme.Colored(p.colors.Muted)}
		}},
	}}
}

// meantFor chooses the host and the provider of a task that no session works on yet.
func (p *tasksPage) meantFor(cx *core.Scope) core.Node {
	f := p.board.Form
	choice := func(id string, label, none func(*core.Scope) string, value *core.Signal[string], options func() []ui.Option[string]) core.Node {
		return core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(180), Gap: 4}, Children: []core.Node{
			theme.Textf(func() string { return label(cx) }, 12, ui.Medium, p.colors.Muted),
			motion.Select[string]{TestID: id, LabelFunc: func() string { return label(cx) }, Value: value.Get, OnChange: value.Set, Style: core.Style{Width: core.Pct(100)}, OptionsFunc: func() []ui.Option[string] {
				return state.TaskOptions(none(cx), value.Get(), options())
			}},
		}}
	}
	return core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 10}, Children: []core.Node{
		choice("task-host", locales.TaskBoardHost, locales.TaskBoardAnyHost, f.Host, p.board.HostOptions),
		choice("task-provider", locales.TaskBoardProvider, locales.TaskBoardAnyProvider, f.Provider, p.board.ProviderOptions),
	}}
}

// evidence is what shows that the task is done, with the place for more.
func (p *tasksPage) evidence(cx *core.Scope) core.Node {
	b, f := p.board, p.board.Form
	return core.View{TestID: "task-evidence", Style: core.Style{Gap: 8, Padding: core.All(10), CornerRadius: 8, BorderWidth: 1}, StyleFunc: func() core.Style {
		border := p.colors.Line()
		if f.NeedsEvidence.Get() {
			border = p.colors.Danger()
		}
		return core.Style{BorderColor: border}
	}, Children: []core.Node{
		theme.Textf(func() string { return locales.TaskBoardEvidence(cx) }, 12.5, ui.Semibold, p.colors.Text),
		core.Each(func() []protocol.TaskEvidence { return state.TaskEvidenceOf(b) }, func(e protocol.TaskEvidence) string { return e.At.String() + e.Text + e.URL }, func(cx *core.Scope, item func() protocol.TaskEvidence, i func() int) core.Node {
			id := "task-evidence-" + strconv.Itoa(i())
			detail := func() string {
				t, _ := b.Current()
				return state.TaskEvidenceDetail(cx, t, item())
			}
			color := func() core.Color {
				if t, _ := b.Current(); !t.EvidenceCounts(item()) {
					return p.colors.Muted()
				}
				return p.colors.Text()
			}
			text := core.Text{TestID: id, ContentFunc: detail, Style: core.Style{FontSize: 12.5}, StyleFunc: theme.Colored(color)}
			if url := item().URL; url != "" {
				return motion.Button{TestID: id + "-open", LabelFunc: detail, OnPress: func(core.PressEvent) { cx.OpenURL(url, nil) }, Children: []core.Node{text}}
			}
			return text
		}),
		p.field(cx, "task-evidence-text", locales.TaskBoardEvidenceText, f.EvidenceText, true),
		p.field(cx, "task-evidence-url", locales.TaskBoardEvidenceUrl, f.EvidenceURL, false),
	}}
}

// field is an input under its name.
func (p *tasksPage) field(cx *core.Scope, id string, label func(*core.Scope) string, value *core.Signal[string], multiline bool) core.Node {
	name := func() string { return label(cx) }
	in := motion.Input{TestID: id, Value: value.Get, OnChange: value.Set, Multiline: multiline, LabelFunc: name, Style: core.Style{Width: core.Pct(100)}}
	if multiline {
		in.Style.MinHeight, in.Style.MaxHeight = core.Pt(60), core.Pt(180)
	}
	return core.View{Style: core.Style{Gap: 4}, Children: []core.Node{theme.Textf(name, 12, ui.Medium, p.colors.Muted), in}}
}
