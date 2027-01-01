package sidebar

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
	"github.com/yldm-ai/kaji/packages/protocol"
)

// cardSaysRunes is more than the two lines of a card hold.
const cardSaysRunes = 160

// cardText is what a card tells of its conversation beside the title and the time.
type cardText struct {
	provider, extends string
	// model is who answers, which stands where a state would.
	model string
	kind  state.AttentionKind
	// status names the state, "" for a conversation that is read and rests.
	status string
	// says is what it asks for, what went wrong, what it works on, or its last words.
	says string
	// place is its project, and its branch or folder where that says more.
	place          string
	added, removed int
}

// conversationText reads the card's text from the session and its workspace, which may be nil. showBranch lets it name the branch.
func conversationText(cx *core.Scope, s *protocol.SessionSnapshot, w *protocol.Workspace, project string, showBranch bool) cardText {
	if s == nil {
		return cardText{kind: state.AttentionIdle, place: project}
	}
	t := cardText{provider: s.Provider, kind: state.SessionAttention(*s), place: project}
	switch t.kind {
	case state.AttentionIdle:
	case state.AttentionWorking:
		t.status = cmp.Or(theme.WaitingLabel(cx, *s), theme.ActivityLabel(cx, protocol.SessionActivity(*s)), theme.AttentionLabel(cx, t.kind))
	default:
		t.status = theme.AttentionLabel(cx, t.kind)
	}
	t.says = cardSays(s, t.kind, s.Title)
	if w != nil {
		if where := cardWhere(*w, project, s.Title, showBranch); where != "" {
			t.place = strings.TrimPrefix(project+" · "+where, " · ")
		}
		if st := w.CheckoutStatus; st != nil {
			t.added, t.removed = st.Additions, st.Deletions
		}
	}
	return t
}

// cardSays is what matters in the state of s, without the words that title has already.
func cardSays(s *protocol.SessionSnapshot, kind state.AttentionKind, title string) string {
	text := ""
	switch kind {
	case state.AttentionPermission:
		if len(s.PendingPermissions) > 0 {
			p := &s.PendingPermissions[0]
			// A command is shown as it is, not as Markdown.
			if text = cmp.Or(p.Command, p.FilePath); text != "" {
				return cutCardText(text)
			}
			text = cmp.Or(p.Description, p.Title, p.ToolName)
		}
	case state.AttentionQuestion:
		if len(s.PendingQuestions) > 0 {
			q := &s.PendingQuestions[0]
			if len(q.Questions) > 0 {
				text = q.Questions[0].Question
			}
			text = cmp.Or(text, q.Title, q.PlanText)
		}
	case state.AttentionFailed, state.AttentionUsageLimited:
		text = s.LastError
	case state.AttentionWorking:
		text = s.LastUserText
	}
	for _, words := range []string{text, s.LastAssistantText, s.LastUserText} {
		prompt := words == s.LastUserText
		if words = oneLine(protocol.PlainMarkdown(words)); words != "" && !repeatsTitle(words, title, prompt) {
			return cutCardText(words)
		}
	}
	return ""
}

// repeatsTitle reports whether text says what title does. Kaji makes the title of the prompt, which therefore repeats it when it only begins so. An answer that begins with the same words goes on with news.
func repeatsTitle(text, title string, prompt bool) bool {
	title = strings.TrimRight(oneLine(title), "…. ")
	if title == "" {
		return false
	}
	return strings.TrimRight(text, "…. ") == title || prompt && (strings.HasPrefix(text, title) || strings.HasPrefix(title, text))
}

// oneLine is text without line breaks, which would take the two lines of a card.
func oneLine(text string) string { return strings.Join(strings.Fields(text), " ") }

// cutCardText is text on one line and no longer than a card needs.
func cutCardText(text string) string {
	text = oneLine(text)
	n := 0
	for i := range text {
		if n++; n > cardSaysRunes {
			return strings.TrimRight(text[:i], " ") + "…"
		}
	}
	return text
}

// cardWhere is the branch or the name of a workspace, "" where it repeats the project or the title or was made up by Kaji.
func cardWhere(w protocol.Workspace, project, title string, showBranch bool) string {
	branch := w.CurrentBranch()
	for _, name := range []string{branch, w.Title} {
		if name == branch && !showBranch {
			continue
		}
		if shownBranch(name) != "" && name != project && name != title {
			return name
		}
	}
	return ""
}

// readCard is the text of a session that runs on the active computer, or on host when that is not "" (tracked).
func readCard(cx *core.Scope, app *state.AppState, host, sessionID, workspaceID string, placed bool) cardText {
	s, w := app.Session(sessionID), app.WorkspaceByID(workspaceID)
	project := ""
	if host == "" {
		if w != nil {
			project = app.ProjectName(w.ProjectID)
		}
	} else {
		s, w = nil, nil
		if h, ok := app.RemoteHost(host); ok {
			if i := slices.IndexFunc(h.Sessions, func(s protocol.SessionSnapshot) bool { return s.ID == sessionID }); i >= 0 {
				s = &h.Sessions[i]
			}
			if i := slices.IndexFunc(h.Workspaces, func(w protocol.Workspace) bool { return w.ID == workspaceID }); i >= 0 {
				w = &h.Workspaces[i]
				if i := slices.IndexFunc(h.Projects, func(p protocol.Project) bool { return p.ID == w.ProjectID }); i >= 0 {
					project = h.Projects[i].Name
				}
			}
		}
	}
	if placed {
		project = ""
	}
	t := conversationText(cx, s, w, project, app.Shell.SidebarShowBranch.Get())
	if s != nil {
		t.extends = app.ProviderExtends(s.Provider)
		t.model = app.ModelTitle(s.Provider, s.Model)
	}
	return t
}

// card draws one conversation: who works on it or what state it is in, its title, what it says or waits for, and where.
type card struct {
	testID string
	// name is what assistive technology reads, and hint what the state's color and shape tell.
	name, title, hint, age func() string
	text                   func() cardText
	active                 func() bool
	open                   func()
	// actions are its menu, built for the button under the pointer and for a right click. It has none without them.
	actions func(*core.Scope) []core.Node
	menuID  string
}

func cardTitle(cx *core.Scope, text func() string) core.Node {
	return core.Text{ContentFunc: text, MaxLines: 2, Style: core.Style{FontSize: 13, LineHeight: 18, FontWeight: ui.Semibold}, StyleFunc: theme.Colored(ui.ColorsOf(cx).Text)}
}

// cardSpeech is what the agent of a card asks for or said last.
func cardSpeech(cx *core.Scope, text func() string) core.Node {
	return core.Show{When: func() bool { return text() != "" }, Then: func(*core.Scope) core.Node {
		return core.Text{ContentFunc: text, MaxLines: 2, Style: core.Style{FontSize: 12, LineHeight: 17}, StyleFunc: theme.Colored(ui.ColorsOf(cx).Muted)}
	}}
}

// cardFace is the surface of a card. cursor marks the one that the keys act on.
func cardFace(colors ui.Colors, active, pointed, cursor bool) core.Style {
	s := core.Style{Background: colors.Raised(), BorderColor: colors.Line(), BorderWidth: 1, CornerRadius: 10}
	switch {
	case active:
		s.Background, s.BorderColor = ui.Mix(s.Background, colors.Accent(), 0.07), colors.Accent()
	case pointed:
		s.Background, s.BorderColor = ui.Mix(s.Background, colors.Text(), 0.025), colors.Border()
	}
	if cursor {
		s.BorderColor = colors.Accent()
	}
	return s
}

func (c card) Render(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	hovered, open := core.NewSignal(cx, false), core.NewSignal(cx, false)
	pointed := func() bool { return hovered.Get() || open.Get() }
	ink := func() core.Color { return theme.AttentionColor(c.text().kind, cx.Dark(), colors.Muted()) }
	quiet := func(text func() string, style core.Style) core.Node {
		style.FontSize = 11
		return core.Text{ContentFunc: text, MaxLines: 1, Style: style, StyleFunc: theme.Colored(colors.Muted)}
	}
	// The first and the last line always take their height, so a card keeps its own while its state changes under the pointer.
	head := core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Height: core.Pt(18), MinWidth: core.Pt(0)}, Children: []core.Node{
		core.Show{When: func() bool { return c.text().provider != "" }, Then: func(*core.Scope) core.Node {
			return core.Dynamic(func(*core.Scope) core.Node {
				t := c.text()
				return theme.ProviderMark{Provider: t.provider, Extends: t.extends, Size: 14}
			})
		}},
		core.View{Style: core.Style{Direction: core.Row, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, Children: []core.Node{
			core.Show{When: func() bool { return c.text().status != "" }, Then: func(*core.Scope) core.Node {
				return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, Height: core.Pt(18), Padding: core.Symmetric(0, 7), CornerRadius: 9, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
					StyleFunc: func() core.Style { return core.Style{Background: ui.Alpha(ink(), 0.12)} },
					Children: []core.Node{
						theme.IconOf(func() *core.SVG { return theme.AttentionGlyph(c.text().kind)() }, 11, ink),
						core.Text{ContentFunc: func() string { return c.text().status }, MaxLines: 1, Style: core.Style{FontSize: 11, FontWeight: ui.Medium, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, StyleFunc: theme.Colored(ink)},
					}}
			}, Else: func(*core.Scope) core.Node {
				return quiet(func() string { return c.text().model }, core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)})
			}},
		}},
		// The button for the menu takes the place of the time.
		core.Show{When: func() bool { return c.actions == nil || !pointed() }, Then: func(*core.Scope) core.Node {
			return quiet(c.age, core.Style{FlexShrink: core.NoShrink})
		}, Else: func(*core.Scope) core.Node {
			return core.View{Style: core.Style{Width: core.Pt(22), FlexShrink: core.NoShrink}}
		}},
	}}
	changed := func() bool { t := c.text(); return t.added+t.removed > 0 }
	count := func(s func(cardText) string, ink func(bool) core.Color) core.Node {
		return core.Text{ContentFunc: func() string { return s(c.text()) }, MaxLines: 1, Style: core.Style{FontSize: 10.5, FontFamily: ui.Mono}, StyleFunc: func() core.Style { return core.Style{Color: ink(cx.Dark())} }}
	}
	face := motion.Button{TestID: c.testID, LabelFunc: c.name, HintFunc: c.hint, Selected: c.active, OnPress: func(core.PressEvent) { c.open() },
		Style:     core.Style{Gap: 5, Padding: core.Symmetric(10, cardInset), MinWidth: core.Pt(0), Hover: &core.Style{}},
		StyleFunc: func() core.Style { return cardFace(colors, c.active(), pointed(), false) },
		Children: []core.Node{
			head,
			cardTitle(cx, c.title),
			cardSpeech(cx, func() string { return c.text().says }),
			core.Show{When: func() bool { return c.text().place != "" || changed() }, Then: func(*core.Scope) core.Node {
				return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Height: core.Pt(15), MinWidth: core.Pt(0)}, Children: []core.Node{
					quiet(func() string { return c.text().place }, core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}),
					core.Show{When: changed, Then: func(*core.Scope) core.Node {
						return core.View{Style: core.Style{Direction: core.Row, Gap: 3, FlexShrink: core.NoShrink}, Children: []core.Node{
							count(func(t cardText) string { return "+" + strconv.Itoa(t.added) }, theme.StatusSuccess),
							count(func(t cardText) string { return "-" + strconv.Itoa(t.removed) }, theme.StatusDanger),
						}}
					}},
				}}
			}},
		}}
	body := core.View{
		OnMouseEnter: func(core.MouseEvent) { hovered.Set(true) },
		OnMouseLeave: func(core.MouseEvent) { hovered.Set(false) },
		Children:     []core.Node{face},
	}
	if c.actions == nil {
		return body
	}
	body.Children = append(body.Children, core.Show{When: pointed, Then: func(cx *core.Scope) core.Node {
		return core.View{Style: core.Style{Position: core.Absolute, Top: core.Pt(7), Right: core.Pt(7)}, Children: []core.Node{motion.Menu{
			TestID: c.menuID, LabelFunc: func() string { return locales.NavMore(cx) },
			Open: open.Get, OnOpenChange: func(v bool, _ base.Reason) { open.Set(v) },
			Face:     motion.MenuFace{Style: core.Style{Height: core.Pt(24), Width: core.Pt(26), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, CornerRadius: 6}, Children: []core.Node{theme.Icon(lucide.Ellipsis, 15, colors.Muted)}},
			Children: c.actions(cx),
		}}}
	}})
	return ui.ContextMenu{Trigger: body, Children: c.actions(cx)}
}

// conversationCard is a conversation in the list of all tasks. placed leaves its project out below a heading that names it.
func conversationCard(cx *core.Scope, app *state.AppState, pins *core.Persisted[[]sessionPin], item func() shortcutSession, now func() time.Time, dismiss func(), rowID, menuID string, placed bool) core.Node {
	id := item().id
	text := core.NewMemo(cx, func() cardText { return readCard(cx, app, "", id, item().workspaceID, placed) })
	return card{
		testID: rowID + id,
		name:   func() string { return protocol.WorkspaceSessionTitle(item().workspace, item().title) },
		title:  func() string { return item().caption() },
		hint:   func() string { return text.Get().status },
		age: func() string {
			since := item().updated
			if item().bucket == protocol.BucketRunning {
				since = time.Time{}
				if s := app.Session(id); s != nil && s.TurnStartedAt != nil {
					since = *s.TurnStartedAt
				}
			}
			if since.IsZero() {
				return ""
			}
			return minuteAge(app.HostTime(now()).Sub(since))
		},
		text:   text.Get,
		active: func() bool { return app.ActiveNav.Get() == state.NavWorkspace && app.SelectedSessionID.Get() == id },
		open: func() {
			if session := app.Session(id); session == nil || session.Archived {
				return
			}
			if app.OpenSession(id) && dismiss != nil {
				dismiss()
			}
		},
		actions: func(cx *core.Scope) []core.Node { return sessionActions(cx, app, pins, id) },
		menuID:  menuID + id,
	}.Render(cx)
}
