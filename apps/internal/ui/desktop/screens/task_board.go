package screens

import (
	"slices"
	"strconv"
	"strings"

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

// actions are the counts of what needs somebody, and New task.
func (p *tasksPage) actions(cx *core.Scope) core.Node {
	count := func(id, reason string, label func(*core.Scope) string) core.Node {
		n := func() int { return p.board.Board.Get().Attention[reason] }
		return core.Show{When: func() bool { return n() > 0 }, Then: func(cx *core.Scope) core.Node {
			return core.Text{TestID: "task-board-count-" + id, ContentFunc: func() string { return label(cx) + " " + strconv.Itoa(n()) }, Style: core.Style{FontSize: 12, FontWeight: ui.Medium}, StyleFunc: func() core.Style { return core.Style{Color: p.attentionColor(cx, reason)} }}
		}}
	}
	return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12}, Children: []core.Node{
		count("failed", protocol.TaskAttentionFailed, locales.TaskBoardFailed),
		count("blocked", protocol.TaskAttentionBlocked, locales.TaskBoardBlocked),
		count("needs-input", protocol.TaskAttentionNeedsInput, locales.TaskBoardNeedsInput),
		core.Show{When: p.board.Loaded.Get, Then: func(cx *core.Scope) core.Node {
			return motion.Action{TestID: "task-board-new", TextFunc: func() string { return locales.TaskBoardNew(cx) }, Icon: lucide.Plus, Variant: ui.ButtonPrimary, Size: ui.SizeSmall, OnPress: p.board.New}
		}},
	}}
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
		core.Show{When: p.single, Then: p.switcher},
		dragdrop.Area{Children: []core.Node{
			core.View{Style: core.Style{Direction: core.Row, FlexGrow: 1, MinHeight: core.Pt(0), Gap: 8}, Children: all},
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
			Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0), MinHeight: core.Pt(0), CornerRadius: 10, BorderWidth: 1, Padding: core.Edges{Top: 10}, Gap: 8},
			StyleFunc: func() core.Style {
				border := p.colors.Line()
				if over.Get() {
					border = p.colors.Accent()
				}
				return core.Style{Background: p.colors.Inset(), BorderColor: border}
			},
			Children: []core.Node{
				core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Padding: core.Symmetric(0, 10), FlexShrink: core.NoShrink}, Children: []core.Node{
					core.View{Style: core.Style{Width: core.Pt(8), Height: core.Pt(8), CornerRadius: 4}, StyleFunc: func() core.Style { return core.Style{Background: taskColumnColor(cx, p.colors, name)} }},
					theme.Textf(func() string { return state.TaskColumnLabel(cx, name) }, 12.5, ui.Semibold, p.colors.Text),
					core.Text{TestID: "task-count-" + name, ContentFunc: func() string { return strconv.Itoa(p.board.Count(name)) }, Style: core.Style{FontSize: 12, FontWeight: ui.Medium}, StyleFunc: theme.Colored(p.colors.Muted)},
				}},
				core.Scroll{Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)}, Children: []core.Node{
					core.View{Style: core.Style{Gap: 6, Padding: core.Edges{Left: 8, Right: 8, Bottom: 10}}, Children: []core.Node{
						core.Each(tasks, taskKey, func(cx *core.Scope, item func() protocol.TaskRecord, _ func() int) core.Node { return p.card(cx, item) }),
						core.Show{When: func() bool { return p.board.Count(name) == 0 }, Then: func(cx *core.Scope) core.Node {
							return core.Text{ContentFunc: func() string { return locales.TaskBoardEmpty(cx) }, Style: core.Style{FontSize: 12, Padding: core.Symmetric(6, 2)}, StyleFunc: theme.Colored(p.colors.Faint)}
						}},
						core.Show{When: func() bool { return hidden() > 0 }, Then: func(cx *core.Scope) core.Node {
							return core.Text{TestID: "task-more-" + name, ContentFunc: func() string { return locales.TaskBoardMore(cx, hidden()) }, Style: core.Style{FontSize: 12, Padding: core.Symmetric(6, 2)}, StyleFunc: theme.Colored(p.colors.Faint)}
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

// card is a task in its column. It opens on a press and can be dragged to another column.
func (p *tasksPage) card(cx *core.Scope, item func() protocol.TaskRecord) core.Node {
	id := item().ID
	title := func() string { return state.TaskTitle(cx, item()) }
	waits := func() string { return state.TaskAttentionLabel(cx, item()) }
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
			motion.Button{TestID: "task-card-" + id, OnPress: func(core.PressEvent) { p.board.Show(core.Untracked(cx, item)) },
				LabelFunc: func() string {
					return strings.Join(slices.DeleteFunc([]string{title(), waits(), place()}, func(s string) bool { return s == "" }), ", ")
				},
				Style: core.Style{Padding: core.All(9), CornerRadius: 8, BorderWidth: 1, Gap: 4, AlignItems: core.AlignStretch},
				StyleFunc: func() core.Style {
					border := p.colors.Line()
					if a := state.TaskAttention(item()); a != "" {
						border = p.attentionColor(cx, a)
					}
					return core.Style{Background: p.colors.Surface(), BorderColor: border}
				},
				Children: []core.Node{
					core.Text{ContentFunc: title, MaxLines: 3, Style: core.Style{FontSize: 13, FontWeight: ui.Medium}, StyleFunc: theme.Colored(p.colors.Text)},
					line("task-waits-"+id, waits, 3, func() core.Color { return p.attentionColor(cx, state.TaskAttention(item())) }),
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
				return core.Style{Width: core.Pt(min(620, w-40))}
			}
			return core.Style{}
		},
		Children: []core.Node{
			core.Scroll{Style: core.Style{MaxHeight: core.Pct(100), FlexShrink: core.Shrink(1), MinHeight: core.Pt(0)}, Children: []core.Node{
				core.View{Style: core.Style{Gap: 12, Padding: core.Symmetric(2, 2)}, Children: []core.Node{
					core.Show{When: func() bool { return !isNew() }, Then: p.standing},
					p.field(cx, "task-title", locales.TaskBoardTaskTitle, f.Title, false),
					p.field(cx, "task-body", locales.TaskBoardBody, f.Body, true),
					core.Show{When: func() bool { t, _ := b.Current(); return t.SessionID == "" }, Then: p.meantFor},
					p.field(cx, "task-issues", locales.TaskBoardIssues, f.Issues, false),
					p.field(cx, "task-pull-requests", locales.TaskBoardPullRequests, f.PullRequests, false),
					core.Show{When: func() bool { return !isNew() }, Then: func(cx *core.Scope) core.Node {
						return core.Group{
							p.field(cx, "task-blocked", locales.TaskBoardBlockedBy, f.Blocked, false),
							core.Show{When: func() bool { t, _ := b.Current(); return t.SessionID == "" }, Then: func(cx *core.Scope) core.Node {
								return p.field(cx, "task-session", locales.TaskBoardSession, f.Session, false)
							}},
							p.evidence(cx),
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
			core.Show{When: acceptable, Then: func(cx *core.Scope) core.Node {
				return motion.Action{TestID: "task-accept", TextFunc: func() string { return locales.TaskBoardAccept(cx) }, Icon: lucide.Check, Variant: ui.ButtonOutline, Disabled: f.Busy.Get, OnPress: func() { b.MoveCurrent(protocol.TaskColumnDone) }}
			}},
			motion.Action{TestID: "task-save", TextFunc: func() string { return locales.ActionSave(cx) }, Variant: ui.ButtonPrimary, Busy: f.Busy.Get, OnPress: b.Save},
		},
	}
}

// standing says where the open task is and what it waits for, moves it, and leads to its session and its links.
func (p *tasksPage) standing(cx *core.Scope) core.Node {
	b := p.board
	task := func() protocol.TaskRecord { t, _ := b.Current(); return t }
	waits := func() string { return state.TaskAttentionLabel(cx, task()) }
	link := func(id string, icon func() *core.SVG, text func() string, url string) core.Node {
		return motion.Action{TestID: id, TextFunc: text, Icon: icon, Variant: ui.ButtonGhost, Size: ui.SizeSmall, OnPress: func() { cx.OpenURL(url, nil) }}
	}
	return core.View{Style: core.Style{Gap: 8}, Children: []core.Node{
		core.Show{When: func() bool { return waits() != "" }, Then: func(cx *core.Scope) core.Node {
			return core.Text{TestID: "task-editor-waits", ContentFunc: waits, Style: core.Style{FontSize: 13, FontWeight: ui.Medium}, StyleFunc: func() core.Style { return core.Style{Color: p.attentionColor(cx, state.TaskAttention(task()))} }}
		}},
		core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Wrap: core.Wrap, Gap: 6}, Children: []core.Node{
			motion.Select[string]{TestID: "task-column", LabelFunc: func() string { return locales.TaskBoardMove(cx) }, OnChange: b.MoveCurrent,
				Value: func() string {
					if t := task(); t.Card != nil {
						return t.Card.Column
					}
					return ""
				},
				OptionsFunc: func() []ui.Option[string] {
					out := make([]ui.Option[string], len(protocol.TaskColumns))
					for i, c := range protocol.TaskColumns {
						out[i] = ui.Option[string]{Value: c, Label: state.TaskColumnLabel(cx, c)}
					}
					return out
				}},
			core.Show{When: func() bool { return task().SessionID != "" }, Then: func(cx *core.Scope) core.Node {
				return motion.Action{TestID: "task-open-session", TextFunc: func() string { return locales.TaskBoardOpenSession(cx) }, Icon: lucide.MessageSquare, Variant: ui.ButtonGhost, Size: ui.SizeSmall, OnPress: func() { b.OpenSession(core.Untracked(cx, task)) }}
			}},
			core.Each(func() []protocol.TaskPullRequest { return task().PullRequests }, func(pr protocol.TaskPullRequest) string { return pr.URL }, func(cx *core.Scope, item func() protocol.TaskPullRequest, i func() int) core.Node {
				return link("task-pr-"+strconv.Itoa(i()), lucide.GitPullRequest, func() string { return state.TaskLinkLabel("PR", item().URL) }, item().URL)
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
			text := core.Text{TestID: id, ContentFunc: func() string { return state.TaskEvidenceText(item()) }, Style: core.Style{FontSize: 12.5}, StyleFunc: theme.Colored(p.colors.Text)}
			if url := item().URL; url != "" {
				return motion.Button{TestID: id + "-open", LabelFunc: text.ContentFunc, OnPress: func(core.PressEvent) { cx.OpenURL(url, nil) }, Children: []core.Node{text}}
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
