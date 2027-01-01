package pages

import (
	"strconv"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// taskPage is the mounted task board.
type taskPage struct {
	cx     *core.Scope
	app    *state.AppState
	board  *state.TaskBoardState
	colors phone.Colors
}

// PhoneTasks is the task board of the fleet, one column at a time.
func PhoneTasks(cx *core.Scope, app *state.AppState) core.Node {
	return phone.ListPage(cx, func(cx *core.Scope) core.Node {
		p := &taskPage{cx: cx, app: app, board: app.TaskBoard, colors: phone.ColorsOf(cx)}
		p.board.Follow(cx)
		list := phone.Column("tasks-list", core.Dynamic(p.rows))
		list.OnRefresh = p.board.Refresh
		return core.View{TestID: "tasks-page", Style: phone.Fill, Children: []core.Node{
			phone.PageHeader(cx, func() string { return locales.TaskBoardTitle(cx) }, phone.Back(cx, app), core.Show{When: p.board.Loaded.Get, Then: func(cx *core.Scope) core.Node {
				return phone.IconButton{TestID: "task-new", Icon: lucide.Plus, Label: func() string { return locales.TaskBoardNew(cx) }, Tint: p.colors.Text, Disabled: p.offline, OnPress: p.board.New}
			}}),
			phone.OfflineBar(cx, app),
			phone.Chips(cx, "task-columns", p.chips, p.board.Column.Get, p.board.Column.Set),
			phone.UnderBar(cx, list, func() bool { return true }),
			p.sheet(),
		}}
	})
}

func (p *taskPage) offline() bool { return !phone.Online(p.app) }

// chips are the five columns. All of them show, as a task can be moved to an empty one.
func (p *taskPage) chips() []phone.Chip {
	out := make([]phone.Chip, len(protocol.TaskColumns))
	for i, c := range protocol.TaskColumns {
		out[i] = phone.Chip{ID: c, Text: state.TaskColumnLabel(p.cx, c), Count: p.board.Count(c), Waits: p.board.ColumnWaits(c)}
	}
	return out
}

// rows are the tasks of the chosen column, or why there are none.
func (p *taskPage) rows(cx *core.Scope) core.Node {
	failed := core.Show{When: func() bool { return p.board.Failed.Get() != "" }, Then: func(*core.Scope) core.Node {
		return phone.Pad(0, fault("tasks-failed", p.board.Failed.Get, p.colors.Danger))
	}}
	if !p.board.Loaded.Get() {
		if p.board.Failed.Get() != "" || p.offline() {
			return failed
		}
		return phone.Pad(0, core.View{TestID: "tasks-reading", Style: core.Style{AlignItems: core.AlignCenter, Padding: core.All(32)}, Children: []core.Node{ui.Spinner{LabelFunc: func() string { return locales.TaskBoardReading(cx) }}}})
	}
	column := p.board.Column.Get()
	tasks := func() []protocol.TaskRecord { return p.board.Tasks(column) }
	hidden := func() int { return p.board.Count(column) - len(tasks()) }
	return core.Group{
		failed,
		core.Show{When: func() bool { return p.board.Count(column) == 0 }, Then: func(cx *core.Scope) core.Node {
			return phone.Empty(cx, "tasks-empty", lucide.SquareKanban, func() string { return locales.TaskBoardEmpty(cx) }, nil)
		}, Else: func(cx *core.Scope) core.Node {
			return phone.Card(cx, "tasks-card", core.Each(tasks, func(t protocol.TaskRecord) string { return t.ID + "@" + t.ServerID }, p.row))
		}},
		core.Show{When: func() bool { return hidden() > 0 }, Then: func(cx *core.Scope) core.Node {
			return phone.Pad(0, phone.Label(func() string { return locales.TaskBoardMore(cx, hidden()) }, phone.TypeMeta, p.colors.Faint, 1))
		}},
	}
}

// row is a task: what it is called, its priority/assignee/due/labels, why it needs somebody, and where it runs with its links.
func (p *taskPage) row(cx *core.Scope, item func() protocol.TaskRecord, _ func() int) core.Node {
	id := item().ID
	title := func() string { return state.TaskTitle(cx, item()) }
	meta := func() string { return state.TaskMetaLine(cx, item()) }
	waits := func() string { return state.TaskAttentionLabel(cx, item()) }
	place := func() string { return state.TaskPlace(item()) }
	line := func(id string, text func() string, style core.Style, tint func() core.Color, lines int) core.Node {
		return core.Show{When: func() bool { return text() != "" }, Then: func(*core.Scope) core.Node {
			l := phone.Label(text, style, tint, lines)
			l.TestID = id
			return l
		}}
	}
	// Without an icon the hairline under it starts at the edge of its words.
	return plainRow{core.View{Children: []core.Node{phone.OrderPress(cx, "task-row-"+id, func() string { return phone.Spoken(title(), meta(), waits(), place()) }, core.Style{MinHeight: core.Pt(56), Padding: core.Symmetric(10, phone.Inset), Gap: 2, JustifyContent: core.JustifyCenter, AlignItems: core.AlignStretch},
		func() { p.board.Show(core.Untracked(cx, item)) },
		phone.Label(title, phone.TypeLabel, p.colors.Text, 2),
		line("task-meta-"+id, meta, phone.TypeMeta, func() core.Color {
			if t := item(); t.IsOverdue(time.Now()) || (t.Card != nil && t.Card.Priority == protocol.TaskPriorityUrgent) {
				return p.colors.Danger()
			}
			return p.colors.Muted()
		}, 2),
		line("task-waits-"+id, waits, phone.TypeBody, func() core.Color { return p.attention(item()) }, 2),
		line("task-place-"+id, place, phone.TypeMeta, p.colors.Faint, 1),
	)}}}
}

// attention is rose for what failed and orange for what waits.
func (p *taskPage) attention(t protocol.TaskRecord) core.Color {
	if t.Attention() == protocol.TaskAttentionFailed {
		return p.colors.Danger()
	}
	return p.colors.Waiting()
}

// sheet is the open task: what it is, where it stands, what it is linked to, and what shows that it is done.
func (p *taskPage) sheet() core.Node {
	cx, b, f := p.cx, p.board, p.board.Form
	isNew := func() bool { return f.ID.Get() == "" }
	task := func() protocol.TaskRecord { t, _ := b.Current(); return t }
	free := func() bool { return task().SessionID == "" }
	open := func() bool { t := task(); return t.Card != nil && t.Card.Column != protocol.TaskColumnDone }
	rejectable := func() bool {
		t := task()
		return t.Card != nil && (t.Card.Column == protocol.TaskColumnReview || t.Card.Column == protocol.TaskColumnDone)
	}
	return phone.Sheet{TestID: "task-sheet", Open: f.Open.Get, OnClose: b.Close, Title: func() string {
		if isNew() {
			return locales.TaskBoardNew(cx)
		}
		return locales.TaskBoardEdit(cx)
	}, Children: []core.Node{
		core.View{Style: core.Style{Gap: 14, Padding: core.Edges{Top: 4, Left: phone.Inset, Right: phone.Inset, Bottom: 16}}, Children: []core.Node{
			core.Show{When: isNew, Then: func(cx *core.Scope) core.Node {
				return p.choiceOf("task-new-column", locales.TaskBoardMove, f.Column.Get, f.Column.Set, func() []ui.Option[string] {
					return state.TaskNewColumnOptions(cx)
				})
			}},
			core.Show{When: func() bool { return !isNew() }, Then: p.standing},
			p.field("task-title", locales.TaskBoardTaskTitle, f.Title, core.KeyboardDefault, false),
			p.field("task-body", locales.TaskBoardBody, f.Body, core.KeyboardDefault, true),
			p.choiceOf("task-priority", locales.TaskBoardPriority, f.Priority.Get, f.Priority.Set, func() []ui.Option[string] {
				return state.TaskPriorityOptions(cx, locales.TaskBoardNoPriority(cx))
			}),
			p.field("task-assignee", locales.TaskBoardAssignee, f.Assignee, core.KeyboardDefault, false),
			p.field("task-due", locales.TaskBoardDueAt, f.DueAt, core.KeyboardDefault, false),
			p.field("task-labels", locales.TaskBoardLabels, f.Labels, core.KeyboardDefault, false),
			core.Show{When: free, Then: func(cx *core.Scope) core.Node {
				return core.Group{
					p.choice("task-host", locales.TaskBoardHost, locales.TaskBoardAnyHost, f.Host, b.HostOptions),
					p.choice("task-provider", locales.TaskBoardProvider, locales.TaskBoardAnyProvider, f.Provider, b.ProviderOptions),
				}
			}},
			p.field("task-issues", locales.TaskBoardIssues, f.Issues, core.KeyboardURL, false),
			p.field("task-pull-requests", locales.TaskBoardPullRequests, f.PullRequests, core.KeyboardURL, false),
			core.Show{When: func() bool { return !isNew() }, Then: func(cx *core.Scope) core.Node {
				return core.Group{
					p.field("task-blocked", locales.TaskBoardBlockedBy, f.Blocked, core.KeyboardDefault, false),
					p.field("task-failure", locales.TaskBoardFailureReason, f.FailureReason, core.KeyboardDefault, false),
					core.Show{When: free, Then: func(*core.Scope) core.Node {
						return p.field("task-session", locales.TaskBoardSession, f.Session, core.KeyboardURL, false)
					}},
					p.evidence(cx),
					core.Show{When: rejectable, Then: func(*core.Scope) core.Node {
						return p.field("task-reject-note", locales.TaskBoardRejectNote, f.RejectNote, core.KeyboardDefault, false)
					}},
				}
			}},
			core.Show{When: func() bool { return f.Failed.Get() != "" }, Then: func(*core.Scope) core.Node {
				return fault("task-refused", f.Failed.Get, p.colors.Danger)
			}},
			phone.Button{TestID: "task-save", Kind: phone.Primary, Text: func() string { return locales.ActionSave(cx) }, Disabled: p.offline, Busy: f.Busy.Get, OnPress: b.Save},
			core.Show{When: open, Then: func(cx *core.Scope) core.Node {
				return phone.Button{TestID: "task-accept", Icon: lucide.Check, Text: func() string { return locales.TaskBoardAccept(cx) }, Disabled: func() bool { return p.offline() || f.Busy.Get() }, OnPress: func() { b.MoveCurrent(protocol.TaskColumnDone) }}
			}},
			core.Show{When: rejectable, Then: func(cx *core.Scope) core.Node {
				return phone.Button{TestID: "task-reject", Icon: lucide.RotateCcw, Text: func() string { return locales.TaskBoardReject(cx) }, Disabled: func() bool { return p.offline() || f.Busy.Get() }, OnPress: b.RejectCurrent}
			}},
		}},
	}}
}

// standing says what the open task waits for, moves it, and leads to its session and its links.
func (p *taskPage) standing(cx *core.Scope) core.Node {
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
	link := func(id string, icon phone.Icon, text func() string, url string) core.Node {
		return phone.ActionRow{TestID: id, Icon: icon, Text: text, Push: true, OnPress: func() { cx.OpenURL(url, nil) }}
	}
	issues := func() []string {
		if t := task(); t.Card != nil {
			return t.Card.Issues
		}
		return nil
	}
	return core.Group{
		core.Show{When: func() bool { return waits() != "" }, Then: func(*core.Scope) core.Node {
			l := phone.Label(waits, phone.TypeBody, func() core.Color { return p.attention(task()) }, 0)
			l.TestID = "task-sheet-waits"
			return l
		}},
		core.Show{When: func() bool { return sessionErr() != "" }, Then: func(*core.Scope) core.Node {
			l := phone.Label(sessionErr, phone.TypeMeta, p.colors.Danger, 0)
			l.TestID = "task-sheet-session-error"
			return l
		}},
		core.Show{When: func() bool { return acceptance() != "" }, Then: func(*core.Scope) core.Node {
			l := phone.Label(acceptance, phone.TypeMeta, func() core.Color {
				if a := task().Acceptance; a != nil && a.Status == protocol.TaskRejected {
					return p.colors.Waiting()
				}
				return p.colors.Muted()
			}, 0)
			l.TestID = "task-sheet-acceptance"
			return l
		}},
		p.choiceOf("task-column", locales.TaskBoardMove, func() string {
			if t := task(); t.Card != nil {
				return t.Card.Column
			}
			return ""
		}, b.MoveCurrent, func() []ui.Option[string] {
			out := make([]ui.Option[string], 0, len(protocol.TaskColumns)+1)
			for _, c := range protocol.TaskColumns {
				out = append(out, ui.Option[string]{Value: c, Label: state.TaskColumnLabel(cx, c)})
			}
			out = append(out, ui.Option[string]{Value: protocol.TaskColumnNone, Label: state.TaskColumnLabel(cx, protocol.TaskColumnNone)})
			return out
		}),
		core.Show{When: func() bool { t := task(); return t.SessionID != "" || len(t.PullRequests) > 0 || len(issues()) > 0 }, Then: func(cx *core.Scope) core.Node {
			return core.View{TestID: "task-links", Style: core.Style{Margin: core.Symmetric(0, -phone.Inset)}, Children: []core.Node{
				core.Show{When: func() bool { return task().SessionID != "" }, Then: func(cx *core.Scope) core.Node {
					return phone.ActionRow{TestID: "task-open-session", Icon: lucide.MessageSquare, Text: func() string { return locales.TaskBoardOpenSession(cx) }, Value: func() string { return state.TaskHostName(task()) }, Push: true, OnPress: func() { b.OpenSession(core.Untracked(cx, task)) }}
				}},
				core.Each(func() []protocol.TaskPullRequest { return task().PullRequests }, func(pr protocol.TaskPullRequest) string { return pr.URL }, func(cx *core.Scope, item func() protocol.TaskPullRequest, i func() int) core.Node {
					return link("task-pr-"+strconv.Itoa(i()), lucide.GitPullRequest, func() string { return state.TaskLinkLabel("PR", item().URL) }, item().URL)
				}),
				core.Each(issues, func(l string) string { return l }, func(cx *core.Scope, item func() string, i func() int) core.Node {
					return link("task-issue-"+strconv.Itoa(i()), lucide.CircleDot, func() string { return state.TaskLinkLabel("Issue", item()) }, item())
				}),
			}}
		}},
	}
}

// evidence is what shows that the task is done, with the place for more.
func (p *taskPage) evidence(cx *core.Scope) core.Node {
	f := p.board.Form
	return core.View{TestID: "task-evidence", Style: core.Style{Gap: 14}, Children: []core.Node{
		phone.Label(func() string { return locales.TaskBoardEvidence(cx) }, phone.TypeSection, func() core.Color {
			if f.NeedsEvidence.Get() {
				return p.colors.Danger()
			}
			return p.colors.Muted()
		}, 1),
		core.Each(func() []protocol.TaskEvidence { return state.TaskEvidenceOf(p.board) }, func(e protocol.TaskEvidence) string { return e.At.String() + e.Text + e.URL }, func(cx *core.Scope, item func() protocol.TaskEvidence, i func() int) core.Node {
			id := "task-evidence-" + strconv.Itoa(i())
			detail := func() string {
				t, _ := p.board.Current()
				return state.TaskEvidenceDetail(cx, t, item())
			}
			tint := func() core.Color {
				if t, _ := p.board.Current(); !t.EvidenceCounts(item()) {
					return p.colors.Muted()
				}
				return p.colors.Text()
			}
			if url := item().URL; url != "" {
				return core.View{Style: core.Style{Margin: core.Symmetric(0, -phone.Inset)}, Children: []core.Node{phone.ActionRow{TestID: id, Icon: lucide.Link, Text: detail, Push: true, OnPress: func() { cx.OpenURL(url, nil) }}}}
			}
			l := phone.Label(detail, phone.TypeBody, tint, 0)
			l.TestID = id
			return l
		}),
		p.field("task-evidence-text", locales.TaskBoardEvidenceText, f.EvidenceText, core.KeyboardDefault, true),
		p.field("task-evidence-url", locales.TaskBoardEvidenceUrl, f.EvidenceURL, core.KeyboardURL, false),
	}}
}

// field is an input under its name. An address and an ID are taken as typed.
func (p *taskPage) field(id string, label func(*core.Scope) string, value *core.Signal[string], keyboard core.KeyboardType, multiline bool) core.Node {
	name := func() string { return label(p.cx) }
	return core.View{Style: core.Style{Gap: 6}, Children: []core.Node{
		phone.Label(name, phone.TypeMeta, p.colors.Muted, 2),
		phone.Field{TestID: id, Value: value.Get, OnChange: value.Set, Label: name, Placeholder: func() string { return "" }, Keyboard: keyboard, Exact: keyboard == core.KeyboardURL, Multiline: multiline},
	}}
}

func (p *taskPage) choice(id string, label, none func(*core.Scope) string, value *core.Signal[string], options func() []ui.Option[string]) core.Node {
	return p.choiceOf(id, label, value.Get, value.Set, func() []ui.Option[string] { return state.TaskOptions(none(p.cx), value.Get(), options()) })
}

func (p *taskPage) choiceOf(id string, label func(*core.Scope) string, value func() string, set func(string), options func() []ui.Option[string]) core.Node {
	name := func() string { return label(p.cx) }
	return core.View{Style: core.Style{Gap: 6}, Children: []core.Node{
		phone.Label(name, phone.TypeMeta, p.colors.Muted, 2),
		motion.Select[string]{TestID: id, LabelFunc: name, Value: value, OnChange: set, OptionsFunc: options, Style: phoneSelect},
	}}
}
