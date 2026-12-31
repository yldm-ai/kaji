package sidebar

import (
	"cmp"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/internal/ui/shortcuts"
	"github.com/yldm-ai/kaji/apps/internal/ui/sidebar"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/internal/ui/usageview"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// The overview is Kaji Desktop's sidebar until the user asks for the list of all tasks: the main chat, the pull requests, what waits for a decision, what runs, and the machines, each with what it counts.

const (
	overviewRows   = 6
	overviewRecent = 5
	recentSection  = "overview:recent"
)

// tasksListed reports whether the sidebar lists all tasks in place of the overview (tracked): the user asked for the list, or for something that only the list shows.
func tasksListed(app *state.AppState) bool {
	return app.Shell.SidebarTasks.Get() || app.SelectedLabelID.Get() != "" || app.ShowArchived.Get() || app.SidebarFilter.Get() != ""
}

// listTasks turns the list of all tasks on, or goes back to the overview, which has no filters.
func listTasks(app *state.AppState, on bool) {
	_ = app.Shell.SidebarTasks.Set(on)
	if !on {
		app.SelectedLabelID.Set("")
		app.ShowArchived.Set(false)
		app.SidebarFilter.Set("")
	}
}

// overviewRow is a line of one of the overview's groups.
type overviewRow struct {
	id, title string
	// host is the remote host it is on, "" for the active one.
	host, hostName string
	workspace      string
	since          time.Time
	kind           state.AttentionKind
	terminal       bool
	automation     state.AutomationAlert
	// bucket is the state of a session, and open whether its workspace is not archived.
	bucket string
	open   bool
}

func (r overviewRow) key() string { return r.host + "/" + r.id }

type overviewPlace struct {
	title string
	open  bool
}

var overviewPlacesPool = sync.Pool{
	New: func() any {
		return make(map[string]overviewPlace, 128)
	},
}

// decisions are what waits for the user on every host, as Home counts it (tracked).
func decisions(app *state.AppState) []overviewRow {
	var names map[string]string
	if len(app.RemoteHosts()) > 0 {
		names = hostNames(app)
	}
	terms := app.Home.WaitingTerminals()
	waiting := app.Home.Waiting()
	alerts := app.AutomationAlerts()
	out := make([]overviewRow, 0, len(terms)+len(waiting))
	for i := range terms {
		t := &terms[i]
		out = append(out, overviewRow{id: t.Terminal.ID, title: cmp.Or(t.Terminal.Title, t.Workspace.Title), workspace: t.Workspace.ID, kind: state.AttentionQuestion, terminal: true})
	}
	for i := range waiting {
		r := &waiting[i]
		out = append(out, overviewRow{id: r.Workspace.ID, title: desktopRowTitle(r.Workspace, r.Top.Title), host: r.HostID, hostName: names[r.HostID], workspace: r.Workspace.ID, since: r.Since, kind: r.Kind})
	}
	for i := range alerts {
		a := &alerts[i]
		if a.Reason == protocol.AttentionPermission && !a.Offline {
			out = append(out, overviewRow{id: a.Key(), title: a.Name, host: a.HostID, hostName: names[a.HostID], kind: state.AttentionPermission, automation: *a})
		}
	}
	return out
}

func hostNames(app *state.AppState) map[string]string {
	remotes := app.RemoteHosts()
	names := make(map[string]string, len(remotes))
	for i := range remotes {
		names[remotes[i].ID] = remotes[i].Name
	}
	return names
}

// topSession leaves out what belongs to another session.
func topSessionPtr(s *protocol.SessionSnapshot) bool {
	return !s.Archived && s.ParentSessionID == "" && s.SideChatOf == ""
}

// sessionRows are the sessions of every host the app reaches; the active host's ID is "" (tracked).
func sessionRows(app *state.AppState) []overviewRow {
	localWS := app.Workspaces.Get()
	localSess := app.Sessions.Get()
	remotes := app.RemoteHosts()
	totalSess := len(localSess)
	for i := range remotes {
		if remotes[i].Status != state.RemoteOffline {
			totalSess += len(remotes[i].Sessions)
		}
	}
	if totalSess == 0 {
		return nil
	}
	places := overviewPlacesPool.Get().(map[string]overviewPlace)
	defer func() {
		clear(places)
		overviewPlacesPool.Put(places)
	}()
	rows := make([]overviewRow, 0, totalSess)
	add := func(host, hostName string, workspaces []protocol.Workspace, sessions []protocol.SessionSnapshot) {
		if len(sessions) == 0 {
			return
		}
		clear(places)
		for i := range workspaces {
			w := &workspaces[i]
			places[w.ID] = overviewPlace{w.Title, !w.Archived}
		}
		for i := range sessions {
			s := &sessions[i]
			if !topSessionPtr(s) {
				continue
			}
			at := places[s.WorkspaceID]
			bucket := protocol.SessionStateBucket(*s)
			since := s.UpdatedAt
			if bucket == protocol.BucketRunning {
				since = time.Time{}
				if s.TurnStartedAt != nil {
					since = *s.TurnStartedAt
				}
			}
			rows = append(rows, overviewRow{
				id:        s.ID,
				title:     sessionNamePtr(s, at.title),
				host:      host,
				hostName:  hostName,
				workspace: s.WorkspaceID,
				open:      at.open,
				bucket:    bucket,
				since:     since,
			})
		}
	}
	add("", "", localWS, localSess)
	for i := range remotes {
		h := &remotes[i]
		if h.Status != state.RemoteOffline {
			add(h.ID, h.Name, h.Workspaces, h.Sessions)
		}
	}
	return rows
}

// running are the sessions at work, the longest first.
func running(sessions []overviewRow) []overviewRow {
	n := 0
	for i := range sessions {
		if sessions[i].bucket == protocol.BucketRunning {
			n++
		}
	}
	if n == 0 {
		return nil
	}
	rows := make([]overviewRow, 0, n)
	for i := range sessions {
		if sessions[i].bucket == protocol.BucketRunning {
			rows = append(rows, sessions[i])
		}
	}
	if len(rows) > 1 {
		slices.SortStableFunc(rows, func(a, b overviewRow) int {
			if a.since.IsZero() != b.since.IsZero() {
				if a.since.IsZero() {
					return 1
				}
				return -1
			}
			return a.since.Compare(b.since)
		})
	}
	return rows
}

func sessionName(s protocol.SessionSnapshot, workspace string) string {
	return sessionNamePtr(&s, workspace)
}

func sessionNamePtr(s *protocol.SessionSnapshot, workspace string) string {
	if s.Title == "" || protocol.IsDefaultSessionTitle(s.Title) {
		return cmp.Or(workspace, s.Title, s.ID)
	}
	return s.Title
}

// local are the sessions in the open workspaces of the active host.
func local(sessions []overviewRow) []overviewRow {
	n := 0
	for i := range sessions {
		if sessions[i].host == "" && sessions[i].open {
			n++
		}
	}
	if n == 0 {
		return nil
	}
	rows := make([]overviewRow, 0, n)
	for i := range sessions {
		if sessions[i].host == "" && sessions[i].open {
			rows = append(rows, sessions[i])
		}
	}
	return rows
}

// recent are the sessions of the active host that last did something and neither run nor wait.
func recent(sessions []overviewRow) []overviewRow {
	var top [overviewRecent]overviewRow
	n := 0
	for i := range sessions {
		r := &sessions[i]
		if r.host != "" || !r.open || r.bucket == protocol.BucketRunning || r.bucket == protocol.BucketNeedsInput {
			continue
		}
		if n == overviewRecent && !r.since.After(top[overviewRecent-1].since) {
			continue
		}
		pos := n
		for pos > 0 && r.since.After(top[pos-1].since) {
			pos--
		}
		if n < overviewRecent {
			copy(top[pos+1:n+1], top[pos:n])
			top[pos] = *r
			n++
		} else if pos < overviewRecent {
			copy(top[pos+1:], top[pos:overviewRecent-1])
			top[pos] = *r
		}
	}
	if n == 0 {
		return nil
	}
	out := make([]overviewRow, n)
	copy(out, top[:n])
	return out
}

// overviewGroups are the rows of the overview's groups.
type overviewGroups struct{ waiting, running, recent []overviewRow }

func sameOverviewGroups(a, b overviewGroups) bool {
	return slices.EqualFunc(a.waiting, b.waiting, sameOverviewRow) &&
		slices.EqualFunc(a.running, b.running, sameOverviewRow) &&
		slices.EqualFunc(a.recent, b.recent, sameOverviewRow)
}

// machine is a computer of the overview.
type machine struct {
	entry   state.HostEntry
	online  bool
	running int
}

// machines are the computers the app can show, with what runs on each (tracked).
func machines(app *state.AppState, counts map[string]int) []machine {
	active, remotes := app.ActiveHostID.Get(), app.RemoteHosts()
	computers := app.Computers()
	out := make([]machine, 0, len(computers))
	for i := range computers {
		h := &computers[i]
		m := machine{entry: *h}
		if h.ID == active {
			m.online, m.running = app.ConnStatus.Get() == "connected", counts[""]
		} else if idx := slices.IndexFunc(remotes, func(r state.RemoteHost) bool {
			return r.ID == h.ID || h.ServerID != "" && r.ServerID == h.ServerID
		}); idx >= 0 {
			m.online, m.running = remotes[idx].Status != state.RemoteOffline, counts[remotes[idx].ID]
		}
		out = append(out, m)
	}
	return out
}

// queued counts the messages that wait for a session of the active host to finish (tracked).
func queued(app *state.AppState) int {
	n := 0
	sessions := app.Sessions.Get()
	for i := range sessions {
		if !sessions[i].Archived {
			n += len(sessions[i].QueuedMessages)
		}
	}
	return n
}

func (v View) overview(cx *core.Scope) core.Node {
	app, colors := v.App, ui.ColorsOf(cx)
	app.Pulls.Follow(cx, state.PullsBadgeAge)
	now := usageview.MinuteClock(cx)
	dismiss := func() {
		if v.OnDismiss != nil {
			v.OnDismiss()
		}
	}
	sameRows := func(a, b []overviewRow) bool { return slices.EqualFunc(a, b, sameOverviewRow) }
	sessions := core.NewMemoFunc(cx, func() []overviewRow { return sessionRows(app) }, sameRows)
	fresh := core.NewMemoFunc(cx, func() overviewGroups {
		s := sessions.Get()
		return overviewGroups{waiting: decisions(app), running: running(s), recent: recent(s)}
	}, sameOverviewGroups)
	// The rows hold still while the pointer is on the list or the keyboard focus on one of them, as those of the list of all tasks do.
	pointed, focused := core.NewSignal(cx, false), core.NewSignal(cx, false)
	resting := core.NewMemo(cx, func() bool { return pointed.Get() || focused.Get() })
	rest := func(at *core.Signal[bool], on bool) {
		at.Set(on)
		app.Shell.FreezeSidebar(state.FreezeOverview, core.Untracked(cx, resting.Get))
	}
	cx.Cleanup(func() { app.Shell.FreezeSidebar(state.FreezeOverview, false) })
	held := core.NewMemoFunc(cx, func() *overviewGroups {
		// It is set anew once the lists of another host are in.
		app.Shell.SidebarFrozen.Get()
		if !resting.Get() {
			return nil
		}
		g := core.Untracked(cx, fresh.Get)
		return &g
	}, nil)
	// among are the rows that stay in the group while it is held, also when their state changes.
	group := func(of func(overviewGroups) []overviewRow, among func() []overviewRow) *core.Memo[[]overviewRow] {
		return core.NewMemoFunc(cx, func() []overviewRow {
			if h := held.Get(); h != nil {
				return holdRows(among(), of(*h), overviewRow.key, func(now, _ overviewRow) overviewRow { return now })
			}
			return of(fresh.Get())
		}, sameRows)
	}
	waiting := group(func(g overviewGroups) []overviewRow { return g.waiting }, func() []overviewRow { return fresh.Get().waiting })
	runs := group(func(g overviewGroups) []overviewRow { return g.running }, sessions.Get)
	last := group(func(g overviewGroups) []overviewRow { return g.recent }, func() []overviewRow { return local(sessions.Get()) })
	computers := core.NewMemoFunc(cx, func() []machine {
		counts := map[string]int{}
		for _, r := range fresh.Get().running {
			counts[r.host]++
		}
		return machines(app, counts)
	}, func(a, b []machine) bool { return slices.EqualFunc(a, b, sameMachine) })
	queuedCount := core.NewMemo(cx, func() int { return queued(app) })
	p := overviewParts{app: app, colors: colors, now: now.Get, dismiss: dismiss}
	at := func(nav state.NavSection) func() bool { return func() bool { return app.ActiveNav.Get() == nav } }
	open := func(nav state.NavSection) func() { return func() { app.ActiveNav.Set(nav); dismiss() } }
	place := func(id string, icon func() *core.SVG, label func(*core.Scope) string, nav state.NavSection) core.Node {
		// A hidden place that is open shows where the user is, until it is left.
		return core.Show{When: func() bool { return app.Shell.ToolShown(string(nav)) || at(nav)() }, Then: func(cx *core.Scope) core.Node {
			return p.place(id, icon, func() string { return label(cx) }, at(nav), open(nav), nil)
		}}
	}
	mergeable := func() int { return app.Pulls.Count(state.PullsMergeable) }
	drop := newDropTarget(cx, app)
	return core.View{TestID: "sidebar-overview", Ref: &app.Shell.Parts.Sidebar.View, OnFileDragEnter: drop.enter, OnFileDragLeave: drop.leave, OnFileDrop: drop.files,
		Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0)},
		StyleFunc: func() core.Style {
			return core.Style{PaddingEnv: core.EnvEdges{Bottom: core.EnvSafeArea}, Background: theme.SidebarSurface(cx), Borders: core.Edges{Right: 1}, BorderColors: core.EdgeColors{Right: colors.Line()}}
		},
		Children: []core.Node{
			drop.outline(colors),
			core.Show{When: func() bool {
				return app.Bots.Enabled() && (app.Shell.ToolShown(string(state.NavBotHub)) || at(state.NavBotHub)())
			}, Then: func(cx *core.Scope) core.Node {
				return core.View{Style: core.Style{Padding: core.Edges{Top: 8, Left: 8, Right: 8}}, Children: []core.Node{
					p.place("nav-team", lucide.UsersRound, func() string { return locales.PhoneTeam(cx) }, at(state.NavBotHub), func() { app.Bots.SelectBot(""); dismiss() }, nil),
				}}
			}},
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, Padding: core.Edges{Top: 2, Left: 8, Right: 8}, FlexShrink: core.NoShrink}, Children: []core.Node{
				core.View{Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, Children: []core.Node{
					p.place("nav-home", lucide.MessageCircle, func() string { return locales.OverviewMainChat(cx) }, app.HomeShown, func() { app.Home.Show(false); dismiss() }, core.Show{When: func() bool { return app.Home.WaitingCount() > 0 }, Then: func(cx *core.Scope) core.Node {
						return p.end("nav-home-count", func() string { return locales.OverviewToDecide(cx, app.Home.WaitingCount()) })
					}}),
				}},
				motion.IconButton{TestID: "sidebar-new", Icon: lucide.Plus, Size: 28, IconSize: 16, LabelFunc: func() string { return locales.NewWorkspace(cx) }, Tooltip: shortcuts.Tooltip(cx, app, "workspace.new"), OnPress: func() { app.Home.Show(true); dismiss() }},
			}},
			core.View{Style: core.Style{Padding: core.Symmetric(1, 8), FlexShrink: core.NoShrink}, Children: []core.Node{
				core.Show{When: func() bool { return app.Shell.ToolShown(string(state.NavPulls)) || at(state.NavPulls)() }, Then: func(cx *core.Scope) core.Node {
					return p.place("nav-pulls", lucide.GitPullRequest, func() string { return locales.PullsTitle(cx) }, at(state.NavPulls), open(state.NavPulls), core.Show{When: func() bool { return mergeable() > 0 }, Then: func(cx *core.Scope) core.Node {
						return badge("nav-pulls-count", mergeable, func() core.Color { return theme.StatusSuccess(cx.Dark()) })
					}})
				}},
				place("nav-task-board", lucide.SquareKanban, locales.TaskBoardTitle, state.NavTasks),
			}},
			core.Scroll{TestID: "overview-scroll", Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)}, Children: []core.Node{
				core.View{Style: core.Style{Padding: core.Edges{Left: 8, Right: 8, Bottom: 12}, Gap: 1},
					OnMouseEnter: func(core.MouseEvent) { rest(pointed, true) }, OnMouseLeave: func(core.MouseEvent) { rest(pointed, false) },
					Children: []core.Node{
						// The focus holds the rows only while it is on one of them, not on the links below.
						core.View{Style: core.Style{Gap: 1}, OnFocusIn: func() { rest(focused, true) }, OnFocusOut: func() { rest(focused, false) }, Children: []core.Node{
							p.group(cx, "decisions", locales.OverviewDecisions, waiting.Get, true, func(cx *core.Scope, item func() overviewRow) core.Node {
								return p.line(cx, "overview-decision-", item, p.waitsFor(cx, item), func() core.Color { return theme.AttentionColor(item().kind, cx.Dark(), colors.Faint()) }, func() { p.decide(core.Untracked(cx, item)) })
							}),
							p.group(cx, "running", locales.OverviewRunning, runs.Get, false, func(cx *core.Scope, item func() overviewRow) core.Node {
								return p.line(cx, "overview-running-", item, nil, p.sessionDot(cx, item), func() { p.openSession(core.Untracked(cx, item)) })
							}),
							p.recent(cx, last.Get),
							p.machines(cx, computers.Get),
						}},
						p.heading("other", func() string { return locales.OverviewOther(cx) }, nil),
						p.place("nav-tasks", lucide.Layers, func() string { return locales.OverviewAllTasks(cx) }, func() bool { return false }, func() { listTasks(app, true) }, nil),
						place("nav-projects", lucide.FolderGit2, locales.NavProjects, state.NavProjects),
						place("nav-fleet", lucide.LayoutGrid, locales.NavFleet, state.NavFleet),
						place("nav-automations", lucide.Timer, locales.NavAutomations, state.NavAutomations),
						core.Show{When: app.OffersStudio, Then: func(cx *core.Scope) core.Node {
							return shownTool(app, string(state.NavStudio), p.place("nav-studio", lucide.Box, func() string { return "Kaji Studio" }, func() bool { return false }, func() { app.OpenStudio(); dismiss() }, nil))
						}},
						core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4}, Children: []core.Node{
							core.View{Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, Children: []core.Node{
								p.place("nav-settings", lucide.Settings, func() string { return locales.NavSettings(cx) }, at(state.NavSettings), open(state.NavSettings), nil),
							}},
							moreMenu(cx, app, func() bool { return true }, dismiss, true),
						}},
						core.Show{When: func() bool { return queuedCount.Get() > 0 }, Then: func(cx *core.Scope) core.Node {
							return core.Text{TestID: "overview-queued", ContentFunc: func() string { return locales.OverviewQueued(cx, queuedCount.Get()) }, Style: core.Style{FontSize: 12, Padding: core.Edges{Top: 12, Left: 10}}, StyleFunc: theme.Colored(colors.Muted)}
						}},
					}},
			}},
			sidebarFooter(cx, app, v.OnDismiss, true),
			sidebar.DaemonUpdateConfirm(cx, app),
		},
	}
}

func sameOverviewRow(a, b overviewRow) bool {
	return a.id == b.id && a.title == b.title && a.host == b.host && a.hostName == b.hostName && a.workspace == b.workspace && a.since.Equal(b.since) && a.kind == b.kind && a.terminal == b.terminal && a.bucket == b.bucket && a.open == b.open
}

func sameMachine(a, b machine) bool {
	return a.online == b.online && a.running == b.running && a.entry.ID == b.entry.ID && a.entry.Name == b.entry.Name && a.entry.URL == b.entry.URL
}

// overviewParts builds the overview's lines.
type overviewParts struct {
	app     *state.AppState
	colors  ui.Colors
	now     func() time.Time
	dismiss func()
}

func (p overviewParts) decide(r overviewRow) {
	switch {
	case r.terminal:
		p.app.OpenTerminal(r.workspace, r.id)
	case r.workspace == "":
		p.app.OpenAutomationAlert(r.automation)
	case r.host != "":
		p.app.OpenRemoteAttention(r.host, r.workspace)
	default:
		p.app.OpenAttention(r.workspace)
	}
	p.dismiss()
}

func (p overviewParts) openSession(r overviewRow) {
	if r.host != "" {
		p.app.OpenPetSession(state.PetSession{HostID: r.host, WorkspaceID: r.workspace, SessionID: r.id, Kind: state.AttentionWorking}, func() {})
	} else {
		p.app.OpenSession(r.id)
	}
	p.dismiss()
}

// sessionDot tells the sessions that run or wait from the others.
func (p overviewParts) sessionDot(cx *core.Scope, item func() overviewRow) func() core.Color {
	return func() core.Color {
		switch b := item().bucket; b {
		case protocol.BucketRunning, protocol.BucketNeedsInput:
			return theme.StateBucketDot(b, cx.Dark(), p.colors.Border())
		}
		return p.colors.Border()
	}
}

// place is a line that opens a page.
func (p overviewParts) place(id string, icon func() *core.SVG, label func() string, on func() bool, run func(), end core.Node) core.Node {
	children := []core.Node{
		theme.Icon(icon, 16, theme.Inherited),
		core.Text{ContentFunc: label, MaxLines: 1, Style: core.Style{FontSize: 13.5, FontWeight: ui.Medium, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}},
	}
	if end != nil {
		children = append(children, end)
	}
	return motion.Button{TestID: id, LabelFunc: label, Selected: on, OnPress: func(core.PressEvent) { run() },
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 9, Height: core.Pt(32), Padding: core.Symmetric(0, 10), CornerRadius: 8, MinWidth: core.Pt(0)},
		StyleFunc: func() core.Style {
			if on() {
				return core.Style{Background: p.colors.Now().Selection, Color: p.colors.Text()}
			}
			return core.Style{Color: p.colors.Text()}
		}, Children: children}
}

func (p overviewParts) end(id string, text func() string) core.Node {
	return core.Text{TestID: id, ContentFunc: text, MaxLines: 1, Style: core.Style{FontSize: 12, FlexShrink: core.NoShrink}, StyleFunc: theme.Colored(p.colors.Muted)}
}

func badge(id string, count func() int, fill func() core.Color) core.Node {
	return core.Text{TestID: id, ContentFunc: func() string { return strconv.Itoa(count()) }, Style: core.Style{FontSize: 11, FontWeight: ui.Semibold, Padding: core.Symmetric(1, 6), CornerRadius: 9, FlexShrink: core.NoShrink}, StyleFunc: func() core.Style {
		ink := core.RGB(0xffffff)
		if theme.Contrast(ink, fill()) < 3 {
			ink = core.RGB(0x101010)
		}
		return core.Style{Background: fill(), Color: ink}
	}}
}

func (p overviewParts) heading(id string, title func() string, end core.Node) core.Node {
	children := []core.Node{core.Text{ContentFunc: title, MaxLines: 1, Style: core.Style{FontSize: 12, FontWeight: ui.Medium, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, StyleFunc: theme.Colored(p.colors.Muted)}}
	if end != nil {
		children = append(children, end)
	}
	return core.View{TestID: "overview-" + id, Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Padding: core.Edges{Top: 14, Left: 10, Right: 10, Bottom: 4}}, Children: children}
}

// group is a heading with its count and its first rows; it is gone while it has none. strong counts what the user has to act on.
func (p overviewParts) group(cx *core.Scope, id string, title func(*core.Scope) string, rows func() []overviewRow, strong bool, row func(*core.Scope, func() overviewRow) core.Node) core.Node {
	return core.Show{When: func() bool { return len(rows()) > 0 }, Then: func(cx *core.Scope) core.Node {
		count := func() int { return len(rows()) }
		end := p.end("overview-"+id+"-count", func() string { return strconv.Itoa(count()) })
		if strong {
			end = badge("overview-"+id+"-count", count, p.colors.Text)
		}
		return core.View{Style: core.Style{Gap: 1}, Children: []core.Node{
			p.heading(id, func() string { return title(cx) }, end),
			core.EachFunc(func() []overviewRow { r := rows(); return r[:min(len(r), overviewRows)] }, overviewRow.key, sameOverviewRow, func(cx *core.Scope, item func() overviewRow, _ func() int) core.Node { return row(cx, item) }),
			core.Show{When: func() bool { return count() > overviewRows }, Then: func(cx *core.Scope) core.Node {
				text := func() string { return locales.OverviewShowAll(cx, count()-overviewRows) }
				return motion.Button{TestID: "overview-" + id + "-more", LabelFunc: text, OnPress: func(core.PressEvent) { p.app.Home.Show(false); p.dismiss() }, Style: core.Style{Height: core.Pt(26), JustifyContent: core.JustifyCenter, Padding: core.Edges{Left: 27, Right: 10}, CornerRadius: 8}, Children: []core.Node{
					core.Text{ContentFunc: text, MaxLines: 1, Style: core.Style{FontSize: 12}, StyleFunc: theme.Colored(p.colors.Muted)},
				}}
			}},
		}}
	}}
}

// waitsFor says what a row waits for, which is otherwise only in the color of its dot.
func (p overviewParts) waitsFor(cx *core.Scope, item func() overviewRow) func() string {
	return func() string {
		if r := item(); !r.terminal {
			return theme.AttentionLabel(cx, r.kind)
		}
		return locales.TerminalAttentionNeedsInput(cx)
	}
}

// line is a row with a dot: what it is, on which other host, and for how long. says is what the dot means, for assistive technology, and nil where the group's heading tells.
func (p overviewParts) line(cx *core.Scope, prefix string, item func() overviewRow, says func() string, dot func() core.Color, run func()) core.Node {
	id := core.Untracked(cx, item).id
	selected := func() bool {
		r := item()
		return r.host == "" && r.workspace != "" && p.app.ActiveNav.Get() == state.NavWorkspace && p.app.SelectedWorkspaceID.Get() == r.workspace
	}
	hint := func() string {
		host := item().hostName
		if says == nil {
			return host
		}
		if host == "" {
			return says()
		}
		return says() + ", " + host
	}
	return motion.Button{TestID: prefix + id, LabelFunc: func() string { return item().title }, HintFunc: hint, Selected: selected, OnPress: func(core.PressEvent) { run() },
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10, Height: core.Pt(30), Padding: core.Symmetric(0, 10), CornerRadius: 8, MinWidth: core.Pt(0)},
		StyleFunc: func() core.Style {
			if selected() {
				return core.Style{Background: p.colors.Now().Selection}
			}
			return core.Style{}
		}, Children: []core.Node{
			core.View{Style: core.Style{Width: core.Pt(7), Height: core.Pt(7), CornerRadius: 4, FlexShrink: core.NoShrink}, StyleFunc: theme.Filled(dot)},
			core.Text{ContentFunc: func() string { return item().title }, MaxLines: 1, Style: core.Style{FontSize: 13, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, StyleFunc: theme.Colored(p.colors.Text)},
			core.Text{ContentFunc: func() string {
				r, age := item(), ""
				if !r.since.IsZero() {
					now := p.now()
					if r.host == "" {
						now = p.app.HostTime(now)
					}
					// The clock behind it moves by minutes.
					age = shellkit.ShortDuration(max(now.Sub(r.since), time.Minute))
				}
				if r.hostName != "" && age != "" {
					return r.hostName + " · " + age
				}
				return r.hostName + age
			}, MaxLines: 1, Style: core.Style{FontSize: 12, MaxWidth: core.Pct(45), FlexShrink: core.NoShrink}, StyleFunc: theme.Colored(p.colors.Muted)},
		}}
}

func (p overviewParts) recent(cx *core.Scope, rows func() []overviewRow) core.Node {
	open := func() bool { return !p.app.Shell.SectionCollapsed(recentSection) }
	label := func() string { return locales.PaletteRecent(cx) }
	return core.Show{When: func() bool { return len(rows()) > 0 }, Then: func(cx *core.Scope) core.Node {
		folds := &core.Ref{}
		motion.Fold(cx, folds, open)
		return core.View{Ref: folds, Style: core.Style{Gap: 1}, Children: []core.Node{
			motion.Button{TestID: "overview-recent", LabelFunc: label, Expanded: open, OnPress: func(core.PressEvent) { p.app.Shell.ToggleSection(recentSection) }, Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, AlignSelf: core.AlignStart, Gap: 4, Margin: core.Edges{Top: 10}, Padding: core.Symmetric(4, 10), CornerRadius: 6}, Children: []core.Node{
				core.Text{ContentFunc: label, MaxLines: 1, Style: core.Style{FontSize: 12, FontWeight: ui.Medium}, StyleFunc: theme.Colored(p.colors.Muted)},
				theme.Icon(func() *core.SVG {
					if open() {
						return lucide.ChevronDown()
					}
					return lucide.ChevronRight()
				}, 12, p.colors.Muted),
			}},
			core.Show{When: open, Then: func(cx *core.Scope) core.Node {
				return core.EachFunc(rows, overviewRow.key, sameOverviewRow, func(cx *core.Scope, item func() overviewRow, _ func() int) core.Node {
					return p.line(cx, "overview-recent-", item, nil, p.sessionDot(cx, item), func() { p.openSession(core.Untracked(cx, item)) })
				})
			}},
		}}
	}}
}

func (p overviewParts) machines(cx *core.Scope, list func() []machine) core.Node {
	return core.View{Style: core.Style{Gap: 1}, Children: []core.Node{
		p.heading("machines", func() string { return locales.OverviewMachines(cx) }, p.end("overview-machines-count", func() string { return strconv.Itoa(len(list())) })),
		core.EachFunc(list, func(m machine) string { return m.entry.ID }, sameMachine, func(cx *core.Scope, item func() machine, _ func() int) core.Node {
			id := item().entry.ID
			active := func() bool { return p.app.ActiveHostID.Get() == id }
			status := func() string {
				switch m := item(); {
				case !m.online:
					return locales.TailnetOffline(cx)
				case m.running > 0:
					return locales.OverviewRunningCount(cx, m.running)
				}
				return ""
			}
			return motion.Button{TestID: "overview-machine-" + id, LabelFunc: func() string { return item().entry.Name }, HintFunc: status, OnPress: func(core.PressEvent) {
				if p.app.ActiveHostID.GetUntracked() == id && p.app.ConnStatus.GetUntracked() == "connected" {
					p.app.Home.Show(false)
				} else {
					go p.app.ConnectHost(core.Untracked(cx, item).entry)
				}
				p.dismiss()
			}, Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10, Height: core.Pt(30), Padding: core.Symmetric(0, 10), CornerRadius: 8, MinWidth: core.Pt(0)}, Children: []core.Node{
				core.View{Style: core.Style{Width: core.Pt(7), Height: core.Pt(7), CornerRadius: 4, FlexShrink: core.NoShrink}, StyleFunc: func() core.Style {
					if item().online {
						return core.Style{Background: theme.DotSuccess(cx.Dark())}
					}
					return core.Style{Background: p.colors.Border()}
				}},
				core.Text{ContentFunc: func() string { return item().entry.Name }, MaxLines: 1, Style: core.Style{FontSize: 13, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, StyleFunc: func() core.Style {
					s := core.Style{Color: p.colors.Text()}
					if active() {
						s.FontWeight = ui.Medium
					}
					return s
				}},
				p.end("overview-machine-status-"+id, status),
			}}
		}),
	}}
}

// dropTarget opens a folder that is dropped on the sidebar.
type dropTarget struct {
	over         *core.Signal[bool]
	enter, leave func()
	files        func(uris []string)
}

func newDropTarget(cx *core.Scope, app *state.AppState) dropTarget {
	d := dropTarget{over: core.NewSignal(cx, false)}
	// A web page gets the contents of a drop and not where it lies.
	if cx.Env().OS() != core.OSWeb {
		d.enter, d.leave = func() { d.over.Set(true) }, func() { d.over.Set(false) }
		d.files = func(uris []string) {
			d.over.Set(false)
			app.OpenDropped(uris)
		}
	}
	return d
}

func (d dropTarget) outline(colors ui.Colors) core.Node {
	return core.Show{When: d.over.Get, Then: func(*core.Scope) core.Node {
		return core.View{
			TestID:    "sidebar-drop",
			Style:     core.Style{Position: core.Absolute, Top: core.Pt(6), Right: core.Pt(6), Bottom: core.Pt(6), Left: core.Pt(6), CornerRadius: 10, BorderWidth: 2, ZIndex: 30},
			StyleFunc: func() core.Style { return core.Style{BorderColor: colors.Accent()} },
		}
	}}
}
