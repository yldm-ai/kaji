package spaces

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/i18n"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/hostview"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone/navigation"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone/pages"
	"github.com/yldm-ai/kaji/apps/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/internal/ui/shortcuts"
	"github.com/yldm-ai/kaji/apps/internal/ui/sidebar"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// The list's measures: rows live in surface1 cards with a 36pt avatar+status tile so text and hairlines align cleanly.
const (
	phoneCardPad     core.Points = 12
	phoneAvatar      core.Points = 36
	phoneRowTextEdge core.Points = 58 // phoneCardPad + phoneAvatar + 10pt gap
	phoneTile        core.Points = 26
	phoneRowHeight   core.Points = 62
	phoneHeadHeight  core.Points = 44
	// phoneIndent is how far each level of nested workspaces moves a row, at most phoneMaxDepth levels so a deep tree still reads on a narrow phone.
	phoneIndent   = 20
	phoneMaxDepth = 3
)

// phoneList is what the rows of one build of the list share.
type phoneList struct {
	order  func() []string
	cursor func() string
	// selecting is on while a tap chooses a row instead of opening it, before the first one is chosen.
	selecting *core.Signal[bool]
	swipes    *ui.SwipeActionsGroup
	leave     func()
	idx       *sidebar.SidebarIndex
}

// PhoneView is the compact layout's Spaces page: every workspace of the computer by project and of the others by computer, and beside it the boards, the parallel attempts to compare and the archive.
func PhoneView(cx *core.Scope, app *state.AppState) core.Node {
	sh := app.Shell
	colors := phone.ColorsOf(cx)
	view := core.NewSignal(cx, spacesAll)
	if app.ShowArchived.GetUntracked() {
		view.Set(spacesArchived)
	}
	// The archive is the one view that is part of the list's own state.
	cx.Effect(func() {
		archived := app.ShowArchived.Get()
		cx.Untrack(func() {
			switch was := view.Get(); {
			case archived:
				view.Set(spacesArchived)
			case was == spacesArchived:
				view.Set(spacesAll)
			}
		})
	})
	selecting := core.NewSignal(cx, false)
	endSelection := func() {
		selecting.Set(false)
		sh.ClearSelection()
	}
	statusFilter := core.NewSignal(cx, spaceStatusAll)
	projectFilter := core.NewSignal(cx, "")
	clearQuickFilters := func() {
		statusFilter.Set(spaceStatusAll)
		projectFilter.Set("")
	}
	show := func(v string) {
		endSelection()
		if v != spacesAll {
			clearQuickFilters()
		}
		view.Set(v)
		app.ShowArchived.Set(v == spacesArchived)
	}
	searching := core.NewSignal(cx, false)
	filtering := func() bool { return searching.Get() || app.SidebarFilter.Get() != "" }
	endSearch := func() {
		searching.Set(false)
		app.SidebarFilter.Set("")
	}
	arranging := core.NewSignal(cx, false)
	choosing := func() bool { return selecting.Get() || sh.SelectionActive() }
	phone.InPage(cx, func() bool { return view.Get() != spacesAll }, func() { show(spacesAll) })
	phone.InPage(cx, func() bool { return statusFilter.Get() != spaceStatusAll || projectFilter.Get() != "" }, clearQuickFilters)
	phone.InPage(cx, filtering, endSearch)
	phone.InPage(cx, choosing, endSelection)
	// The project can arrive after the user has opened the board and the sheet has closed.
	cx.Effect(func() {
		if phone.Online(app) && app.Boards.CurrentProjectID() != "" {
			cx.Untrack(app.Boards.Refresh)
		}
	})
	workspaceTitle := func() string {
		// The list by status holds the archived ones too, under Done.
		n, archived := 0, sh.GroupingNow() == state.SidebarGroupStatus
		for _, w := range app.Workspaces.Get() {
			if archived || !w.Archived {
				n++
			}
		}
		for _, h := range app.FleetHosts("") {
			n += len(h.Workspaces)
		}
		return locales.NavSpaces(cx) + " · " + strconv.Itoa(n)
	}
	listed := func() bool { v := view.Get(); return v == spacesAll || v == spacesArchived }
	// What the options leave out of the list, which a dot on their icon says.
	narrowed := func() bool { return app.SelectedLabelID.Get() != "" || len(sh.HiddenProvenance.Get()) > 0 }
	actions := func(cx *core.Scope) core.Node {
		return core.Show{When: listed, Then: func(cx *core.Scope) core.Node {
			// The system's bar lays nothing out by itself, so the keys bring their own row.
			return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, FlexShrink: core.NoShrink}, Children: []core.Node{
				phone.IconButton{TestID: "sidebar-search", Icon: lucide.Search, Tint: colors.Text, Label: func() string { return locales.SidebarSearch(cx) }, OnPress: func() {
					if core.Untracked(cx, filtering) {
						endSearch()
					} else {
						searching.Set(true)
					}
				}},
				core.View{Style: core.Style{FlexShrink: core.NoShrink}, Children: []core.Node{
					phone.IconButton{TestID: "sidebar-options", Icon: lucide.Ellipsis, Tint: colors.Text, Label: func() string { return locales.NavMore(cx) }, OnPress: func() { arranging.Set(true) }},
					core.Show{When: narrowed, Then: func(*core.Scope) core.Node {
						return core.View{PointerEvents: core.PointerEventsNone, Style: core.Style{Position: core.Absolute, Top: core.Pt(9), Right: core.Pt(8), Width: core.Pt(8), Height: core.Pt(8), CornerRadius: 4}, StyleFunc: theme.Filled(colors.Unread)}
					}},
				}},
			}}
		}}
	}
	return core.View{TestID: "left-sidebar", Style: phone.Fill, StyleFunc: theme.Filled(colors.Background), Children: []core.Node{
		core.Show{When: func() bool { return view.Get() == spacesAll }, Then: func(cx *core.Scope) core.Node {
			return phone.TabHeader(cx, app, workspaceTitle, actions(cx))
		}, Else: func(cx *core.Scope) core.Node {
			title := func() string {
				switch view.Get() {
				case spacesBoard:
					return locales.PhSpaceBoard(cx)
				case spacesCompare:
					return locales.PhSpaceCompare(cx)
				default:
					return locales.PhSpaceArchived(cx)
				}
			}
			return phone.PageHeader(cx, title, func() { show(spacesAll) }, actions(cx))
		}},
		core.Show{When: func() bool { return listed() && filtering() }, Then: func(cx *core.Scope) core.Node {
			return phone.FilterField(cx, "sidebar-filter", app.SidebarFilter.Get, app.SidebarFilter.Set, func() string { return locales.SidebarFilterPlaceholder(cx) }, endSearch)
		}},
		core.Show{When: listed, Then: func(cx *core.Scope) core.Node {
			return phoneWorkspaces(cx, app, selecting, choosing, endSelection, filtering, statusFilter, projectFilter)
		}, Else: func(cx *core.Scope) core.Node {
			return core.Show{When: func() bool { return view.Get() == spacesBoard }, Then: func(cx *core.Scope) core.Node { return pages.PhoneBoards(cx, app) }, Else: func(cx *core.Scope) core.Node { return pages.PhoneArenas(cx, app) }}
		}},
		phoneArrange(cx, app, arranging, func() { selecting.Set(true) }, show),
		sidebar.DaemonUpdateConfirm(cx, app),
	}}
}

// The views of the Spaces page.
const (
	spacesAll      = "all"
	spacesBoard    = "board"
	spacesCompare  = "compare"
	spacesArchived = "archived"
)

type archivedSortKey struct {
	idx  int
	sec  int64
	nsec int32
}

type phoneArchivedScratch struct {
	keys      []archivedSortKey
	projNames map[string]string
	byProj    map[string]int
	counts    []int
	projIDs   []string
	projSlot  []int
	keySpans  []int
}

var phoneArchivedScratchPool = sync.Pool{
	New: func() any {
		return &phoneArchivedScratch{
			projNames: make(map[string]string, 64),
			byProj:    make(map[string]int, 64),
		}
	},
}

// phoneArchived are the archived workspaces by project, the ones archived last first (tracked). The status list has no place for them.
func phoneArchived(app *state.AppState) []state.SidebarSection {
	query := app.SidebarFilter.Get()
	label := app.SelectedLabelID.Get()
	all := app.Workspaces.Get()

	sc := phoneArchivedScratchPool.Get().(*phoneArchivedScratch)
	defer func() {
		sc.keys = sc.keys[:0]
		clear(sc.projNames)
		clear(sc.byProj)
		sc.counts = sc.counts[:0]
		sc.projIDs = sc.projIDs[:0]
		sc.projSlot = sc.projSlot[:0]
		sc.keySpans = sc.keySpans[:0]
		phoneArchivedScratchPool.Put(sc)
	}()

	matcher := state.NewSearchMatcher(query)
	hasQuery := !matcher.Empty()
	var matching map[string]bool
	if hasQuery {
		matching = make(map[string]bool)
		sessions := app.Sessions.Get()
		for i := range sessions {
			if matcher.Matches(sessions[i].Title) {
				matching[sessions[i].WorkspaceID] = true
			}
		}
	}
	keys := sc.keys[:0]
	for i := range all {
		w := &all[i]
		if !w.Archived {
			continue
		}
		if label != "" && !slices.Contains(w.LabelIDs, label) {
			continue
		}
		if hasQuery && !matching[w.ID] && !matcher.Matches3(w.Title, w.Branch, w.Comment) {
			continue
		}
		t := w.UpdatedAt
		keys = append(keys, archivedSortKey{idx: i, sec: t.Unix(), nsec: int32(t.Nanosecond())})
	}
	sc.keys = keys
	if len(keys) == 0 {
		return nil
	}
	// Sort L1-resident timestamp keys instead of dereferencing ~480B Workspace structs during sort.
	slices.SortStableFunc(keys, func(a, b archivedSortKey) int {
		if a.sec != b.sec {
			if b.sec < a.sec {
				return -1
			}
			return 1
		}
		if a.nsec != b.nsec {
			if b.nsec < a.nsec {
				return -1
			}
			return 1
		}
		return 0
	})

	projects := app.Projects.Get()
	projNames := sc.projNames
	for i := range projects {
		projNames[projects[i].ID] = projects[i].Name
	}
	byProj := sc.byProj
	counts := sc.counts[:0]
	projIDs := sc.projIDs[:0]
	if cap(sc.projSlot) < len(keys) {
		sc.projSlot = make([]int, len(keys))
	} else {
		sc.projSlot = sc.projSlot[:len(keys)]
	}
	projSlot := sc.projSlot
	for pos, k := range keys {
		pid := all[k.idx].ProjectID
		slot, ok := byProj[pid]
		if !ok {
			slot = len(counts)
			byProj[pid] = slot
			counts = append(counts, 0)
			projIDs = append(projIDs, pid)
		}
		counts[slot]++
		projSlot[pos] = slot
	}
	sc.counts = counts
	sc.projIDs = projIDs
	// Build all "project:<pid>" section keys into one flat string slab to avoid N per-section string allocations.
	keyBytes := 0
	for _, pid := range projIDs {
		keyBytes += len("project:") + len(pid)
	}
	var keyB strings.Builder
	keyB.Grow(keyBytes)
	keySpans := sc.keySpans[:0]
	for _, pid := range projIDs {
		start := keyB.Len()
		keyB.WriteString("project:")
		keyB.WriteString(pid)
		keySpans = append(keySpans, start, keyB.Len())
	}
	sc.keySpans = keySpans
	keySlab := keyB.String()

	// Allocate one flat workspace slab across all project sections instead of growing 50+ slices.
	slab := make([]protocol.Workspace, len(keys))
	out := make([]state.SidebarSection, len(counts))
	off := 0
	for slot, n := range counts {
		pid := projIDs[slot]
		out[slot] = state.SidebarSection{
			Kind:       "project",
			Key:        keySlab[keySpans[slot*2]:keySpans[slot*2+1]],
			Name:       projNames[pid],
			ProjectID:  pid,
			Workspaces: slab[off : off : off+n],
		}
		off += n
	}
	for pos, k := range keys {
		slot := projSlot[pos]
		out[slot].Workspaces = append(out[slot].Workspaces, all[k.idx])
	}
	return out
}

func containsFoldASCII(s, lowerQuery string) bool {
	if lowerQuery == "" {
		return true
	}
	if len(s) < len(lowerQuery) {
		return false
	}
	for i := 0; i < len(lowerQuery); i++ {
		if lowerQuery[i] >= 0x80 {
			return strings.Contains(strings.ToLower(s), lowerQuery)
		}
	}
	firstLo := lowerQuery[0]
	firstHi := firstLo
	if firstLo >= 'a' && firstLo <= 'z' {
		firstHi = firstLo - ('a' - 'A')
	}
	qlen := len(lowerQuery)
	limit := len(s) - qlen
	for i := 0; i <= limit; i++ {
		b := s[i]
		if b != firstLo && b != firstHi {
			if b >= 0x80 {
				return strings.Contains(strings.ToLower(s), lowerQuery)
			}
			continue
		}
		matched := true
		for j := 1; j < qlen; j++ {
			c := s[i+j]
			if c >= 'A' && c <= 'Z' {
				c += 'a' - 'A'
			} else if c >= 0x80 {
				return strings.Contains(strings.ToLower(s), lowerQuery)
			}
			if c != lowerQuery[j] {
				matched = false
				break
			}
		}
		if matched {
			return true
		}
	}
	return false
}

type sectionKey struct {
	key              string
	archived, nested bool
}

// sectionsWith keeps the workspaces of secs that keep reports, and the sections that still have one.
func sectionsWith(secs []state.SidebarSection, keep func(protocol.Workspace) bool) []state.SidebarSection {
	out := make([]state.SidebarSection, 0, len(secs))
	for _, sec := range secs {
		var matched []protocol.Workspace
		for _, w := range sec.Workspaces {
			if keep(w) {
				matched = append(matched, w)
			}
		}
		if len(matched) == 0 {
			continue
		}
		cp := sec
		cp.Workspaces = matched
		out = append(out, cp)
	}
	return out
}

// phoneWorkspaces is the concrete Workspaces view: live status at a glance, project cards, recent tasks for one-tap open, and card-wrapped project/computer sections.
func phoneWorkspaces(
	cx *core.Scope,
	app *state.AppState,
	selecting *core.Signal[bool],
	choosing func() bool,
	endSelection func(),
	filtering func() bool,
	statusFilter *core.Signal[spaceStatus],
	projectFilter *core.Signal[string],
) core.Node {
	sh := app.Shell
	baseSections := core.NewMemoFunc(cx, func() []state.SidebarSection {
		if app.ShowArchived.Get() {
			return phoneArchived(app)
		}
		return sh.SidebarSections()
	}, sidebar.SidebarSectionsEqual)
	listFocused := core.NewSignal(cx, false)
	refreshing := core.NewSignal(cx, false)
	cursor := core.NewMemo(cx, func() string {
		if !listFocused.Get() {
			return ""
		}
		return sh.SidebarCursorRow()
	})
	idx := sidebar.NewSidebarIndex(cx, app, func() []string { return nil }, cursor.Get)
	// inProject is the list before the status filter, which chooses from what the pills count.
	inProject := core.NewMemoFunc(cx, func() []state.SidebarSection {
		pf := projectFilter.Get()
		if app.ShowArchived.Get() || pf == "" {
			return baseSections.Get()
		}
		return sectionsWith(baseSections.Get(), func(w protocol.Workspace) bool { return w.ProjectID == pf })
	}, sidebar.SidebarSectionsEqual)
	sections := core.NewMemoFunc(cx, func() []state.SidebarSection {
		sf := statusFilter.Get()
		if app.ShowArchived.Get() || sf == spaceStatusAll {
			return inProject.Get()
		}
		secs := inProject.Get()
		completed, away := sh.CompletedSet(), app.ActiveHostAway()
		idx.TrackSummaries()
		nowT := time.Now()
		out := make([]state.SidebarSection, 0, len(secs))
		for si := range secs {
			sec := &secs[si]
			var matched []protocol.Workspace
			for wi := range sec.Workspaces {
				w := &sec.Workspaces[wi]
				sum := idx.SummaryUntracked(w.ID)
				kind := sidebar.KindFromSummaryPtr(w, sum, nowT)
				if answerable(statusOfKind(kind, sum.Blocked, w.Archived, completed[w.ID]), away) == sf {
					matched = append(matched, *w)
				}
			}
			if len(matched) == 0 {
				continue
			}
			cp := *sec
			cp.Workspaces = matched
			out = append(out, cp)
		}
		return out
	}, sidebar.SidebarSectionsEqual)
	order := core.NewMemoFunc(cx, func() []string {
		secs := sections.Get()
		total := 0
		for si := range secs {
			if !sh.SectionCollapsed(secs[si].Key) {
				total += len(secs[si].Workspaces)
			}
		}
		if total == 0 {
			return nil
		}
		ids := make([]string, 0, total)
		for si := range secs {
			if sh.SectionCollapsed(secs[si].Key) {
				continue
			}
			wsList := secs[si].Workspaces
			for wi := range wsList {
				ids = append(ids, wsList[wi].ID)
			}
		}
		return ids
	}, slices.Equal)
	baseHosts := sidebar.HoldHosts(cx, app, app.FleetHosts)
	// The project filter names one of the active host's projects.
	hostsInProject := func() []state.HostGroup {
		if app.ShowArchived.Get() || projectFilter.Get() != "" {
			return nil
		}
		return baseHosts()
	}
	hosts := core.NewMemoFunc(cx, func() []state.HostGroup {
		hs := hostsInProject()
		sf := statusFilter.Get()
		if sf == spaceStatusAll {
			return hs
		}
		out := make([]state.HostGroup, 0, len(hs))
		for _, h := range hs {
			var matched []state.HostWorkspace
			for _, hw := range h.Workspaces {
				if hostStatus(app, hw) == sf {
					matched = append(matched, hw)
				}
			}
			if len(matched) == 0 {
				continue
			}
			cp := h
			cp.Workspaces = matched
			out = append(out, cp)
		}
		return out
	}, func(a, b []state.HostGroup) bool {
		return slices.EqualFunc(a, b, state.EqualHostGroup)
	})
	counts := core.NewMemo(cx, func() glanceCounts {
		var c glanceCounts
		if app.ShowArchived.Get() {
			return c
		}
		secs := inProject.Get()
		completed, away := sh.CompletedSet(), app.ActiveHostAway()
		idx.TrackSummaries()
		nowT := time.Now()
		var seen map[string]struct{}
		if len(secs) > 1 {
			totalWS := 0
			for si := range secs {
				totalWS += len(secs[si].Workspaces)
			}
			seen = make(map[string]struct{}, totalWS)
		}
		for si := range secs {
			wsList := secs[si].Workspaces
			for wi := range wsList {
				w := &wsList[wi]
				if seen != nil {
					if _, dup := seen[w.ID]; dup {
						continue
					}
					seen[w.ID] = struct{}{}
				}
				sum := idx.SummaryUntracked(w.ID)
				kind := sidebar.KindFromSummaryPtr(w, sum, nowT)
				c.add(answerable(statusOfKind(kind, sum.Blocked, w.Archived, completed[w.ID]), away))
			}
		}
		for _, h := range hostsInProject() {
			for wi := range h.Workspaces {
				c.add(hostStatus(app, h.Workspaces[wi]))
			}
		}
		return c
	})
	l := phoneList{order: order.Get, cursor: cursor.Get, selecting: selecting, swipes: &ui.SwipeActionsGroup{}, leave: func() { app.SidebarOpen.Set(false) }, idx: idx}
	// A finger, a phone's keyboard or a narrow desktop window holds the list still as the sidebar does.
	cx.Cleanup(func() { sh.FreezeSidebar(state.FreezePointer|state.FreezeFocus|state.FreezeTouch, false) })
	hand := phone.NewListHold(cx, func(held bool) { sh.FreezeSidebar(state.FreezeTouch, held) })
	others := func() bool { return !app.ShowArchived.Get() && len(hosts.Get()) > 0 }
	isEmpty := func() bool {
		return !slices.ContainsFunc(sections.Get(), func(sec state.SidebarSection) bool { return len(sec.Workspaces) > 0 })
	}
	list := core.View{
		TestID: "sidebar-list", Focusable: func() bool { return true }, LabelFunc: func() string { return locales.NavWorkspaces(cx) },
		StyleFunc:      func() core.Style { return core.Style{FocusVisible: ui.FocusRing(-2)} },
		OnTouchCapture: hand.OnTouch,
		OnMouseEnter:   func(core.MouseEvent) { sh.FreezeSidebar(state.FreezePointer, true) },
		OnMouseLeave:   func(core.MouseEvent) { sh.FreezeSidebar(state.FreezePointer, false) },
		OnFocusIn: func() {
			listFocused.Set(true)
			sh.FreezeSidebar(state.FreezeFocus, true)
		},
		OnFocusOut: func() {
			listFocused.Set(false)
			sh.FreezeSidebar(state.FreezeFocus, false)
		},
		Children: []core.Node{
			core.Show{When: listFocused.Get, Then: func(cx *core.Scope) core.Node {
				return shortcuts.ListBindings(app, state.ListSidebar, func(id string) { sh.RunSidebarKey(id) })
			}},
			phoneProjectsOverview(cx, app, idx, projectFilter, filtering, choosing),
			phoneRecentTasks(cx, app, idx, baseSections.Get, baseHosts, projectFilter, statusFilter, filtering, choosing, l.leave),
			core.Show{When: others, Then: func(cx *core.Scope) core.Node { return phoneThisHost(cx, app) }},
			core.Show{When: func() bool { return isEmpty() && !others() }, Then: func(cx *core.Scope) core.Node { return phoneEmpty(cx, app, statusFilter, projectFilter) }, Else: func(cx *core.Scope) core.Node {
				// A section is built for its view: the archive starts no sessions, and only a nested list indents its rows.
				key := func(sec state.SidebarSection) sectionKey {
					return sectionKey{sec.Key, app.ShowArchived.Get(), sec.Depth != nil}
				}
				return core.EachFunc(sections.Get, key, state.EqualSidebarSection, func(cx *core.Scope, item func() state.SidebarSection, _ func() int) core.Node {
					return phoneSection(cx, app, item, l)
				})
			}},
			phoneOtherHosts(cx, app, hosts.Get, idx, func() bool { return !isEmpty() }, l.leave),
		},
	}
	page := phone.KeepOffset(cx, phone.Column("spaces-scroll", phoneNotices(cx, app), list))
	page.Refreshing = refreshing.Get
	page.OnRefresh = func() {
		refreshing.Set(true)
		app.RefreshAll()
		// The host pushes its changes one by one, so there is no single answer to wait for.
		cx.AfterFunc(800*time.Millisecond, func() { refreshing.Set(false) })
	}
	page = hand.Scrolls(page)
	topFilters := core.Group{
		phoneStatusGlance(cx, app, counts.Get, statusFilter),
		phoneProjectFilter(cx, app, projectFilter),
		phoneLabelFilter(cx, app),
	}
	if phone.SystemBars(cx) {
		if page.Ref == nil {
			page.Ref = &core.Ref{}
		}
		return core.Group{
			topFilters,
			phone.Foot(cx, page.Ref, func(*core.Scope) core.Node { return page }, core.Show{When: choosing, Then: func(cx *core.Scope) core.Node { return phoneSelection(cx, app, order.Get, endSelection) }}),
		}
	}
	return core.Group{
		topFilters,
		page,
		core.Show{When: choosing, Then: func(cx *core.Scope) core.Node { return phoneSelection(cx, app, order.Get, endSelection) }},
	}
}

// phoneSection is one group of the list: its name and live status, which folds it, then its rows in a surface1 card. A project's name also starts the next conversation in it.
func phoneSection(cx *core.Scope, app *state.AppState, item func() state.SidebarSection, l phoneList) core.Node {
	sh := app.Shell
	colors := phone.ColorsOf(cx)
	collapsed := func() bool { return sh.SectionCollapsed(item().Key) }
	nested := item().Depth != nil
	// An empty group says nothing the chips and the tabs do not.
	return core.Show{When: func() bool { return len(item().Workspaces) > 0 }, Then: func(cx *core.Scope) core.Node {
		header := phoneHead(cx, app, item, l.idx, collapsed)
		if item().Kind == "project" && item().ProjectID != "" && !app.ShowArchived.GetUntracked() {
			header = motion.ContextMenu{Trigger: header, Children: []core.Node{motion.MenuItem{
				TextFunc: func() string { return locales.ShellArchiveProject(cx) }, Icon: lucide.FolderArchive,
				OnSelect: func() { sh.ArchiveProjectWorkspaces(item().ProjectID) },
			}}}
		}
		if topic := item().Name; item().Kind == "topic" && topic != "" {
			header = motion.ContextMenu{Trigger: header, Children: sidebar.TopicActions(cx, app, topic)}
		}
		return core.View{TestID: "sidebar-group-" + item().Key, Style: core.Style{Margin: core.Edges{Bottom: 6}}, Children: []core.Node{
			header,
			core.Show{When: func() bool { return !collapsed() }, Then: func(cx *core.Scope) core.Node {
				return core.View{
					Style:     core.Style{Margin: core.Symmetric(0, phone.Inset), Overflow: core.Hidden}.Merge(phone.Rounded(phone.RadiusCard)),
					StyleFunc: theme.Filled(colors.Surface),
					Children: []core.Node{
						motion.Near[protocol.Workspace, string]{Items: func() []protocol.Workspace { return item().Workspaces }, Key: func(w protocol.Workspace) string { return w.ID }, Equal: state.EqualWorkspace, Height: phoneRowHeight, Row: func(cx *core.Scope, w func() protocol.Workspace) core.Node {
							slot := func() sidebar.TreeSlot { return sidebar.TreeSlot{} }
							if nested {
								slot = func() sidebar.TreeSlot {
									sec, id := item(), w().ID
									return sidebar.TreeSlot{Depth: min(sec.Depth[id], phoneMaxDepth), Children: sec.Children[id]}
								}
							}
							return core.Group{phoneRow(cx, app, w, l, slot, item().Kind != "project"), phoneRule(cx, func() core.Points { return phoneInset(slot) })}
						}},
					},
				}
			}},
		}}
	}}
}

// phoneRule is the line under a row inside a surface1 card, between its text edges.
func phoneRule(cx *core.Scope, inset func() core.Points) core.Node {
	line := phone.ColorsOf(cx).Line
	return core.View{Class: "last:hidden", Style: core.Style{Height: core.Pt(1)}, StyleFunc: func() core.Style {
		return core.Style{Margin: core.Edges{Left: inset(), Right: phoneCardPad}, Background: line()}
	}}
}

// phoneInset is where a row's text starts inside its surface1 card.
func phoneInset(slot func() sidebar.TreeSlot) core.Points {
	return phoneRowTextEdge + core.Points(slot().Depth*phoneIndent)
}

// phoneHead is a group's header: a project's tile in its color, or an icon for a group that is none, then its name, count, and live status summary.
func phoneHead(cx *core.Scope, app *state.AppState, item func() state.SidebarSection, idx *sidebar.SidebarIndex, collapsed func() bool) core.Node {
	colors := phone.ColorsOf(cx)
	sh := app.Shell
	title := func() string { return sidebar.SectionTitle(cx, item()) }
	count := func() string { return strconv.Itoa(len(item().Workspaces)) }
	secCounts := core.NewMemo(cx, func() glanceCounts {
		var c glanceCounts
		// A group of one state has the state for its name.
		if sec := item(); app.ShowArchived.Get() || sec.Kind == "inbox" && sec.Name != state.InboxPinned {
			return c
		}
		away := app.ActiveHostAway()
		for _, w := range sidebar.SectionWorkspaces(app, item()) {
			sum := idx.SummarySnapshot(w.ID)
			kind := sidebar.KindFromSummaryNow(w, sum)
			c.add(answerable(statusOfKind(kind, sum.Blocked, w.Archived, sh.IsCompleted(w.ID)), away))
		}
		return c
	}).Get
	secStatus := func() string {
		c := secCounts()
		switch {
		case c.waiting > 0:
			return locales.PhSpaceWaitingCount(cx, strconv.Itoa(c.waiting))
		case c.blocked > 0:
			return locales.PhSpaceBlockedCount(cx, strconv.Itoa(c.blocked))
		case c.failed > 0:
			return locales.PhSpaceFailedCount(cx, strconv.Itoa(c.failed))
		case c.running > 0:
			return locales.PhSpaceRunningCount(cx, strconv.Itoa(c.running))
		case c.unread > 0:
			return locales.PhSpaceUnreadCount(cx, strconv.Itoa(c.unread))
		default:
			return ""
		}
	}
	project := item().Kind == "project"
	tile := core.View{Style: core.Style{Width: core.Pt(phoneTile), Height: core.Pt(phoneTile), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, FlexShrink: core.NoShrink}.Merge(phone.Rounded(7))}
	if project {
		tile.StyleFunc = func() core.Style {
			if id := item().ProjectID; id != "" {
				return core.Style{Background: theme.IdentityFill(theme.DeriveIdentityName(id))}
			}
			return core.Style{Background: colors.Raised()}
		}
		letter := phone.Label(func() string { return phone.Initial(title()) }, core.Style{FontSize: 14, LineHeight: 18, FontWeight: ui.Bold}, func() core.Color {
			if item().ProjectID != "" {
				return core.RGB(0xFFFFFF)
			}
			return colors.Muted()
		}, 1)
		// The tile does not grow with the text.
		letter.MaxFontSizeMultiplier = 1.2
		tile.Children = []core.Node{letter}
	} else {
		icon := lucide.CircleDot
		if item().Kind == "pinned" || item().Key == "inbox:pinned" {
			icon = lucide.Pin
		} else if item().Kind == "topic" {
			icon = lucide.Shapes
		}
		tile.Children = []core.Node{theme.Icon(icon, 18, colors.Muted)}
	}
	kids := []core.Node{base.Button{
		TestID: "sidebar-section-" + item().Key, LabelFunc: func() string { return phone.Spoken(title(), count(), secStatus()) }, Expanded: func() bool { return !collapsed() }, OnPress: func(core.PressEvent) { app.Shell.ToggleSection(item().Key) },
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, MinHeight: core.Pt(phoneHeadHeight), FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0), Padding: core.Edges{Left: phone.Inset}},
		StyleFunc: func() core.Style {
			return core.Style{Active: &core.Style{Opacity: core.Alpha(.7)}, FocusVisible: ui.FocusRing(-2)}
		},
		Children: []core.Node{
			tile,
			phone.Label(title, phone.TypeName.Merge(core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}), colors.Text, 1),
			phone.Label(count, phone.TypeBody.Merge(core.Style{FontVariant: core.FontTabularNums, FlexShrink: core.NoShrink}), colors.Faint, 1),
			core.Show{When: func() bool { return secStatus() != "" }, Then: func(cx *core.Scope) core.Node {
				return phone.Label(secStatus, phone.TypeMeta.Merge(core.Style{FontWeight: ui.Semibold, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}), func() core.Color { return countsTone(colors, secCounts()) }, 1)
			}},
			theme.IconOf(func() *core.SVG {
				if collapsed() {
					return lucide.ChevronRight()
				}
				return lucide.ChevronDown()
			}, 16, colors.Faint),
		},
	}}
	if project && item().ProjectID != "" && !app.ShowArchived.GetUntracked() {
		id := item().ProjectID
		kids = append(kids, phone.IconButton{TestID: "spaces-new-" + id, Icon: lucide.Plus, Label: func() string { return locales.PhWorkNewSession(cx) + ", " + title() }, Tint: colors.Muted, OnPress: func() { navigation.Of(app.Shell).OpenCompose(navigation.ComposeTarget{Project: id}) }})
	}
	return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Margin: core.Edges{Top: 4}, Padding: core.Edges{Right: 4}}, Children: kids}
}

// phoneAge is how long ago a workspace was active: minutes and hours today, then the day.
func phoneAge(cx *core.Scope, now time.Time) func(time.Duration) string {
	return func(d time.Duration) string {
		at := now.Add(-d)
		midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
		skeleton := "MMMd"
		switch {
		case d < time.Minute:
			return locales.PhoneNow(cx)
		case d < time.Hour:
			return locales.PhSpaceMinutes(cx, int(d.Minutes()))
		case !at.Before(midnight) || d < 6*time.Hour:
			return locales.PhSpaceHours(cx, int(d.Hours()))
		case !at.Before(midnight.AddDate(0, 0, -1)):
			return locales.PhSpaceYesterday(cx)
		case !at.Before(midnight.AddDate(0, 0, -6)):
			skeleton = "E"
		}
		return i18n.FormatDate(i18n.Language(cx), at, i18n.DateOptions{Skeleton: skeleton})
	}
}

// phoneRow is a workspace: its title and what it waits on, that it is at work or how long ago it was active, then its branch and its line counts. In a group that is not its project's, the branch comes after the project's name. What only some workspaces have, a note, nested workspaces and labels, comes on lines under them.
func phoneRow(cx *core.Scope, app *state.AppState, item func() protocol.Workspace, l phoneList, slot func() sidebar.TreeSlot, named bool) core.Node {
	sh := app.Shell
	colors := phone.ColorsOf(cx)
	id := item().ID
	menuOpen := core.NewSignal(cx, false)
	now := l.idx.Now
	summary := l.idx.SummaryFor(cx, id)
	kind := core.NewMemo(cx, func() state.AttentionKind {
		return sidebar.KindFromSummaryNow(item(), summary())
	}).Get
	picked := l.idx.PickedFor(cx, id)
	choosing := func() bool { return l.selecting.Get() || sh.SelectionActive() }
	open := func() {
		if sh.PressWorkspaceRow(id, core.Modifiers{}, cx.Env().AppleKeys(), core.Untracked(cx, l.order)) {
			return
		}
		if l.selecting.GetUntracked() {
			sh.SelectAllWorkspaces([]string{id})
			return
		}
		app.OpenAttention(id)
		l.leave()
	}
	working := func() bool {
		return kind() == state.AttentionWorking && !item().Archived && !sh.IsCompleted(id)
	}
	blocked := func() bool {
		return stuck(kind(), summary().Blocked) && !item().Archived && !sh.IsCompleted(id)
	}
	shown := core.NewMemo(cx, func() bool { return navigation.Of(sh).PhoneShows(navigation.PhoneThread, id) }).Get
	stateWord := core.NewMemo(cx, func() string {
		if blocked() {
			return locales.TaskBoardBlocked(cx)
		}
		if working() {
			return cmp.Or(sidebar.WorkingLabelFromSummary(cx, summary()), theme.AttentionLabel(cx, state.AttentionWorking))
		}
		return sidebar.RowStatusTextFromSummary(cx, app, item(), summary(), kind(), now.Get(), phoneAge(cx, now.Get()))
	}).Get
	title := core.NewMemo(cx, func() string {
		w := item()
		return cmp.Or(state.WorkTitle(w, summary().RowSessionTitle), w.Branch, w.ID)
	}).Get
	branch := func() string {
		if !sh.SidebarShowBranch.Get() {
			return ""
		}
		w := item()
		if w.CurrentBranch() == title() {
			w.Branch, w.CheckoutStatus = "", nil
		}
		return sidebar.BranchOrKind(cx, w)
	}
	unread := func() bool {
		return kind() == state.AttentionReady && !blocked() && !item().Archived && !sh.IsCompleted(id)
	}
	urgent := func() bool {
		if item().Archived || sh.IsCompleted(id) {
			return false
		}
		switch kind() {
		case state.AttentionPermission, state.AttentionQuestion, state.AttentionUsageLimited, state.AttentionFailed, state.AttentionWorking, state.AttentionReady:
			return true
		}
		return blocked()
	}
	word := phone.Label(stateWord, core.Style{LineHeight: 20, FlexShrink: core.NoShrink, FontVariant: core.FontTabularNums}, nil, 1)
	word.StyleFunc = func() core.Style {
		loud := func(tint core.Color) core.Style {
			return core.Style{Color: tint, FontSize: 13, FontWeight: ui.Semibold}
		}
		switch k := kind(); {
		case sh.IsCompleted(id) || item().Archived:
		case k == state.AttentionPermission, k == state.AttentionQuestion, blocked():
			return loud(colors.Waiting())
		case k == state.AttentionFailed:
			return loud(colors.Danger())
		case k == state.AttentionWorking, k == state.AttentionUsageLimited:
			return loud(colors.Up())
		case k == state.AttentionReady:
			return loud(colors.Unread())
		}
		return core.Style{Color: colors.Faint(), FontSize: 13}
	}
	rowTitle := phone.Label(title, phone.TypeBody.Merge(core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}), nil, 1)
	rowTitle.StyleFunc = func() core.Style {
		weight := ui.Medium
		if urgent() {
			weight = ui.Semibold
		}
		return core.Style{Color: colors.Text(), FontWeight: weight}
	}
	second := []core.Node{}
	if named {
		second = append(second, core.Show{When: func() bool { return phone.ProjectName(app, item().ProjectID) != "" }, Then: func(*core.Scope) core.Node {
			return phone.Label(func() string { return phone.ProjectName(app, item().ProjectID) }, phone.TypeMeta.Merge(core.Style{FlexShrink: core.NoShrink, MaxWidth: core.Pct(45), Margin: core.Edges{Right: 6}, FontWeight: ui.Medium}), colors.Muted, 1)
		}})
	}
	second = append(second, phone.Label(branch, phone.TypeMono.Merge(core.Style{LineHeight: 18, FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}), colors.Faint, 1), phoneRowEnd(cx, app, item, summary))
	lead := core.Show{
		When: choosing,
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				PointerEvents: core.PointerEventsNone,
				Style:         core.Style{Width: core.Pt(phoneAvatar), Height: core.Pt(phoneAvatar), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, FlexShrink: core.NoShrink},
				Children: []core.Node{
					core.View{
						Style: core.Style{Width: core.Pt(22), Height: core.Pt(22), CornerRadius: 11, BorderWidth: 1.5, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
						StyleFunc: func() core.Style {
							if picked() {
								return core.Style{Background: colors.AccentFill(), BorderColor: colors.AccentFill()}
							}
							return core.Style{BorderColor: colors.Border()}
						},
						Children: []core.Node{core.Show{When: picked, Then: func(*core.Scope) core.Node {
							return core.View{TestID: "ws-picked-" + id, Children: []core.Node{theme.Icon(lucide.Check, 14, colors.OnAccent)}}
						}}},
					},
				},
			}
		},
		Else: func(cx *core.Scope) core.Node {
			return phone.TileAvatar{
				Project:  func() string { return item().ProjectID },
				Provider: func() string { return summary().RowSessionProvider },
				Size:     phoneAvatar,
				Badge:    func() phone.Badge { return badgeOfKind(kind(), item().Archived, sh.IsCompleted(id)) },
				Behind:   colors.Surface,
			}
		},
	}
	row := base.Button{
		TestID:   "ws-row-" + id,
		Selected: picked,
		LabelFunc: func() string {
			status := theme.AttentionLabel(cx, kind())
			if working() || blocked() {
				status = stateWord()
			}
			parts := []string{title(), status}
			for _, s := range []string{branch(), sidebar.UnmergedText(cx, item()), item().Comment} {
				if s != "" {
					parts = append(parts, s)
				}
			}
			return strings.Join(parts, ", ")
		},
		OnPress: func(core.PressEvent) { open() },
		// Without a hold of its own the row would also take the tap that ends the menu's.
		OnLongPress: func(core.PressEvent) { menuOpen.Set(true) },
		Style:       core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10, FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0), MinHeight: core.Pt(phoneRowHeight)},
		StyleFunc: func() core.Style {
			return core.Style{Padding: core.Edges{Top: 8, Left: phoneCardPad + core.Points(slot().Depth*phoneIndent), Right: 4, Bottom: 8}, Active: &core.Style{Background: colors.Inset()}, FocusVisible: ui.FocusRing(-2)}
		},
		Children: []core.Node{
			lead,
			core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0), Gap: 2}, Children: []core.Node{
				core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6}, Children: []core.Node{
					rowTitle,
					core.Show{When: unread, Then: func(*core.Scope) core.Node {
						return core.View{Style: core.Style{Width: core.Pt(7), Height: core.Pt(7), CornerRadius: 3.5, FlexShrink: core.NoShrink}, StyleFunc: theme.Filled(colors.Unread)}
					}},
					word,
				}},
				core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 0, MinHeight: core.Pt(18)}, Children: second},
			}},
		},
	}
	body := core.View{
		StyleFunc: func() core.Style {
			if picked() || l.idx.IsCursor(id) {
				return core.Style{Background: colors.Inset()}
			}
			if shown() {
				return core.Style{Background: colors.Raised()}
			}
			return core.Style{Background: colors.Surface()}
		},
		Children: []core.Node{
			phoneTint(cx, l.idx, item),
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Padding: core.Edges{Right: 4}}, Children: []core.Node{
				row,
				core.Show{When: func() bool { return !choosing() }, Then: func(cx *core.Scope) core.Node {
					return base.Button{
						TestID:    "ws-history-" + id,
						LabelFunc: func() string { return phone.Spoken(locales.PhWorkSessions(cx), title()) },
						OnPress:   func(core.PressEvent) { navigation.Of(sh).OpenPhoneDetail(navigation.PhoneSessions, id) },
						Style:     core.Style{MinWidth: core.Pt(phone.Target), MinHeight: core.Pt(phone.Target), FlexShrink: core.NoShrink, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Padding: core.Symmetric(0, 8)},
						Children:  []core.Node{phone.Label(func() string { return locales.PhWorkSessions(cx) }, phone.TypeMeta.Merge(core.Style{FontWeight: ui.Medium}), colors.Muted, 1)},
					}
				}},
			}},
			phoneRowBelow(cx, app, l.idx, item, slot, open),
			phoneSnoozeKey(cx, app, item),
		},
	}
	bucket := core.NewMemo(cx, func() string { return summary().Bucket }).Get
	return motion.ContextMenu{
		Open: menuOpen.Get, OnOpenChange: func(o bool, _ base.Reason) { menuOpen.Set(o) },
		Trigger:  phoneSwipe(cx, app, item, l.swipes, choosing, body),
		Children: sidebar.RowMenu(cx, app, item, bucket, summary, l.idx),
	}
}

// phoneSwipe puts what is done most to a workspace behind its row's end: putting it away and keeping it on top, or taking it back out of the archive. A swipe past half of the row puts it away, which Undo takes back.
func phoneSwipe(cx *core.Scope, app *state.AppState, item func() protocol.Workspace, group *ui.SwipeActionsGroup, off func() bool, row core.Node) core.Node {
	sh := app.Shell
	colors := phone.ColorsOf(cx)
	id := item().ID
	action := func(name string, icon phone.Icon, text func() string, fill, tint func() core.Color, press func()) base.SwipeAction {
		return base.SwipeAction{Name: name, TestID: "spaces-" + name + "-" + id, LabelFunc: text, OnPress: press, StyleFunc: theme.Filled(fill),
			Content: core.View{Style: core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 3, Padding: core.Symmetric(0, 6)}, Children: []core.Node{
				theme.IconOf(icon, 21, tint), phone.Label(text, phone.TypeTab, tint, 1),
			}}}
	}
	return base.SwipeActions{Group: group, NoContextMenu: true, ActionWidth: 78, Child: row, ContentStyleFunc: theme.Filled(colors.Surface),
		TrailingFunc: func() []base.SwipeAction {
			switch {
			case off():
				return nil
			case item().Archived:
				return []base.SwipeAction{action("restore", lucide.ArchiveRestore, func() string { return locales.ActionUnarchive(cx) }, colors.Surface3, colors.Text, func() { app.UnarchiveWorkspace(id) })}
			}
			pin := func() string {
				if item().Pinned {
					return locales.ActionUnpin(cx)
				}
				return locales.ActionPin(cx)
			}
			archive := action("archive", lucide.Archive, func() string { return locales.SessionArchive(cx) }, colors.Danger, colors.Background, func() { sh.ConfirmArchiveWorkspace(item(), false) })
			archive.Role = base.SwipeActionDestructive
			return []base.SwipeAction{archive, action("pin", lucide.Pin, pin, colors.Surface3, colors.Text, func() { sh.TogglePin(id) })}
		}}
}

// phoneTint is the color a workspace was given, as a bar at the page's edge.
func phoneTint(cx *core.Scope, idx *sidebar.SidebarIndex, item func() protocol.Workspace) core.Node {
	tint := func() string { return idx.TintFor(item()) }
	return core.Show{When: func() bool { return tint() != "" }, Then: func(cx *core.Scope) core.Node {
		return core.View{TestID: "ws-tint-" + item().ID, Style: core.Style{Position: core.Absolute, Left: core.Pt(3), Top: core.Pt(12), Height: core.Pt(38), Width: core.Pt(3), CornerRadius: 1.5}, StyleFunc: func() core.Style {
			return core.Style{Background: theme.IdentityFill(tint())}
		}}
	}}
}

// phoneRowEnd ends a row's second line: where the workspace came from while the options show it, whether it is muted, and its line counts.
func phoneRowEnd(cx *core.Scope, app *state.AppState, item func() protocol.Workspace, summary func() sidebar.WsSessionSummary) core.Node {
	colors := phone.ColorsOf(cx)
	icon := func(when func() bool, svg func() *core.SVG) core.Node {
		return core.Show{When: when, Then: func(*core.Scope) core.Node { return theme.IconOf(svg, 14, colors.Faint) }}
	}
	provenance := core.NewMemo(cx, func() protocol.WorkspaceProvenance {
		return sidebar.ProvenanceOfSummary(item(), summary())
	}).Get
	counts := func() *protocol.CheckoutStatus {
		if st := item().CheckoutStatus; st != nil && (st.Additions > 0 || st.Deletions > 0) {
			return st
		}
		return nil
	}
	count := func(sign string, of func(*protocol.CheckoutStatus) int, tint func() core.Color) core.Node {
		n := func() int {
			if st := counts(); st != nil {
				return of(st)
			}
			return 0
		}
		return core.Show{When: func() bool { return n() > 0 }, Then: func(*core.Scope) core.Node {
			return phone.Label(func() string { return sign + strconv.Itoa(n()) }, phone.TypeMono.Merge(core.Style{LineHeight: 18}), tint, 1)
		}}
	}
	return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 7, Margin: core.Edges{Left: 8}, FlexShrink: core.NoShrink}, Children: []core.Node{
		icon(func() bool { return app.Shell.SidebarShowSource.Get() && provenance() != protocol.ProvenanceUser }, func() *core.SVG { return sidebar.ProvenanceIcon(provenance())() }),
		icon(shellkit.WorkspaceMuted(cx, item), lucide.BellOff),
		icon(func() bool { st := item().CheckoutStatus; return st != nil && st.Unmerged > 0 && !item().Archived }, lucide.GitMerge),
		count("+", func(st *protocol.CheckoutStatus) int { return st.Additions }, colors.AddText),
		count("−", func(st *protocol.CheckoutStatus) int { return st.Deletions }, colors.DelText),
	}}
}

// phoneRowBelow holds what only some workspaces have: the user's note, the workspaces nested under it, which its mark folds, and its labels, each of which filters the list.
func phoneRowBelow(cx *core.Scope, app *state.AppState, idx *sidebar.SidebarIndex, item func() protocol.Workspace, slot func() sidebar.TreeSlot, open func()) core.Node {
	sh := app.Shell
	id := item().ID
	labels := func() []protocol.WorkspaceLabel { return app.WorkspaceLabels(item()) }
	note := func() bool { return item().Comment != "" }
	marks := func() bool { return slot().Children > 0 || len(labels()) > 0 }
	return core.Show{When: func() bool { return note() || marks() }, Then: func(cx *core.Scope) core.Node {
		colors := phone.ColorsOf(cx)
		folded := func() bool { return sh.SectionCollapsed(state.WorkspaceTreeKey(id)) }
		return core.View{Style: core.Style{Gap: 2, Margin: core.Edges{Top: -4}}, StyleFunc: func() core.Style {
			return core.Style{Padding: core.Edges{Left: phoneInset(slot), Right: phone.Inset, Bottom: 9}}
		}, Children: []core.Node{
			core.Show{When: note, Then: func(cx *core.Scope) core.Node {
				// The row above says the note to assistive technology, and its text opens the workspace as the row does.
				return base.Button{NoFocus: true, OnPress: func(core.PressEvent) { open() }, AccessibilityElementsHidden: func() bool { return true }, Children: []core.Node{
					core.Text{TestID: "ws-comment-" + id, ContentFunc: func() string { return item().Comment }, MaxLines: 2, Style: phone.TypeBody, StyleFunc: theme.Colored(colors.Muted)},
				}}
			}},
			core.Show{When: marks, Then: func(cx *core.Scope) core.Node {
				return phone.Marks(
					core.Show{When: func() bool { return slot().Children > 0 }, Then: func(cx *core.Scope) core.Node {
						waits := idx.NestedWaits(cx, id)
						return phone.Mark(cx, "ws-tree-toggle-"+id, func() string {
							if folded() {
								return sidebar.WithWaits(cx, locales.SidebarExpandNested(cx), waits())
							}
							return locales.SidebarCollapseNested(cx)
						}, func() bool { return !folded() }, func() { sh.ToggleSection(state.WorkspaceTreeKey(id)) },
							theme.Icon(lucide.ListTree, 15, colors.Muted),
							phone.Label(func() string { return strconv.Itoa(slot().Children) }, phone.TypeMeta, colors.Muted, 1),
							sidebar.WaitsGlyph(cx, "ws-tree-waits-"+id, waits, 14),
							theme.IconOf(func() *core.SVG {
								if folded() {
									return lucide.ChevronRight()
								}
								return lucide.ChevronDown()
							}, 14, colors.Faint),
						)
					}},
					core.Each(labels, func(l protocol.WorkspaceLabel) string { return l.ID }, func(cx *core.Scope, l func() protocol.WorkspaceLabel, _ func() int) core.Node {
						return phone.Mark(cx, "ws-label-"+id+"-"+l().ID, func() string { return l().Name }, nil, func() { app.FilterByLabel(l().ID) },
							phone.Swatch(func() core.Color { return theme.IdentityFill(l().Color) }),
							phone.Label(func() string { return l().Name }, phone.TypeMeta.Merge(core.Style{FlexShrink: core.Shrink(1)}), colors.Muted, 1),
						)
					}),
				)
			}},
		}}
	}}
}

// phoneSnoozeKey opens the snooze choices the list's s key asks for (state.RunSidebarKey), which have no button of their own on a phone's row.
func phoneSnoozeKey(cx *core.Scope, app *state.AppState, item func() protocol.Workspace) core.Node {
	menu := app.Shell.SidebarSnoozeMenu
	id := item().ID
	asked := func() bool { return menu.Get() == id }
	return core.Show{When: asked, Then: func(cx *core.Scope) core.Node {
		return core.View{Style: core.Style{Position: core.Absolute, Right: core.Pt(phone.Inset), Bottom: core.Pt(0)}, Children: []core.Node{motion.Menu{
			TestID: "ws-snooze-" + id, LabelFunc: func() string { return locales.InboxSnooze(cx) }, Open: asked,
			OnOpenChange: func(o bool, _ base.Reason) {
				if !o && core.Untracked(cx, asked) {
					menu.Set("")
				}
			},
			Face:     core.View{},
			Children: []core.Node{shellkit.SnoozeItems(cx, app, item, nil, func() { menu.Set("") })},
		}}}
	}}
}

// phoneOtherHosts lists the workspaces of the other computers of the fleet under each one's name, which folds them and starts a session there; choosing a workspace switches to its computer and opens it.
func phoneOtherHosts(cx *core.Scope, app *state.AppState, hosts func() []state.HostGroup, idx *sidebar.SidebarIndex, hasLocal func() bool, onDismiss func()) core.Node {
	colors := phone.ColorsOf(cx)
	return core.Show{When: func() bool { return len(hosts()) > 0 && !app.ShowArchived.Get() }, Then: func(cx *core.Scope) core.Node {
		return core.View{TestID: "sidebar-other-hosts", Children: []core.Node{
			core.Show{When: hasLocal, Then: func(cx *core.Scope) core.Node {
				return phone.SectionHeader(cx, func() string { return locales.PhSpaceOtherComputers(cx) }, func() string { return strconv.Itoa(len(hosts())) })
			}},
			core.EachFunc(hosts, func(h state.HostGroup) string { return h.ID }, state.EqualHostGroup, func(cx *core.Scope, item func() state.HostGroup, _ func() int) core.Node {
				id := item().ID
				return core.View{TestID: "sidebar-host-" + id, Style: core.Style{Margin: core.Edges{Bottom: 6}}, Children: []core.Node{
					phoneHostHead(cx, app, item),
					core.Show{When: func() bool { return !app.Shell.FleetHostFolded(item()) && len(item().Workspaces) > 0 }, Then: func(cx *core.Scope) core.Node {
						return core.View{
							Style:     core.Style{Margin: core.Symmetric(0, phone.Inset), Overflow: core.Hidden}.Merge(phone.Rounded(phone.RadiusCard)),
							StyleFunc: theme.Filled(colors.Surface),
							Children:  []core.Node{phoneHostRows(cx, app, item, idx, onDismiss)},
						}
					}},
				}}
			}),
		}}
	}}
}

// phoneThisHost names the computer whose workspaces come first, above those of the others.
func phoneThisHost(cx *core.Scope, app *state.AppState) core.Node {
	colors := phone.ColorsOf(cx)
	name := func() string { return phone.HostName(app) }
	color := func() string {
		for _, h := range app.Hosts.Get() {
			if h.ID == app.ActiveHostID.Get() {
				return h.Color
			}
		}
		return ""
	}
	return core.View{TestID: "spaces-this-host", Role: core.RoleHeader, LabelFunc: name, Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10, MinHeight: core.Pt(phoneHeadHeight), Margin: core.Edges{Top: 6}, Padding: core.Symmetric(0, phone.Inset)}, Children: []core.Node{
		phoneHostTile(name, color),
		phone.Label(name, phone.TypeName.Merge(core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}), colors.Text, 1),
	}}
}

// phoneHostTile is a computer's icon on its color, which its name decides unless the user did.
func phoneHostTile(name, color func() string) core.Node {
	return core.View{
		Style: core.Style{Width: core.Pt(phoneTile), Height: core.Pt(phoneTile), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, FlexShrink: core.NoShrink}.Merge(phone.Rounded(7)),
		StyleFunc: func() core.Style {
			c := color()
			if c == "" {
				c = theme.DeriveIdentityName(name())
			}
			return core.Style{Background: theme.IdentityFill(c)}
		},
		Children: []core.Node{theme.Icon(lucide.Server, 16, func() core.Color { return core.RGB(0xFFFFFF) })},
	}
}

// phoneHostHead is the header of another computer's group, as phoneHead is of a project's.
func phoneHostHead(cx *core.Scope, app *state.AppState, item func() state.HostGroup) core.Node {
	colors := phone.ColorsOf(cx)
	id := item().ID
	folded := func() bool { return app.Shell.FleetHostFolded(item()) }
	empty := func() bool { return len(item().Workspaces) == 0 }
	name := func() string { return item().Name }
	hostCounts := core.NewMemo(cx, func() glanceCounts {
		var c glanceCounts
		for _, hw := range item().Workspaces {
			c.add(hostStatus(app, hw))
		}
		return c
	}).Get
	status := func() string {
		if item().Offline {
			return locales.HomeHostOffline(cx)
		}
		c := hostCounts()
		switch {
		case c.waiting > 0:
			return locales.PhSpaceWaitingCount(cx, strconv.Itoa(c.waiting))
		case c.blocked > 0:
			return locales.PhSpaceBlockedCount(cx, strconv.Itoa(c.blocked))
		case c.failed > 0:
			return locales.PhSpaceFailedCount(cx, strconv.Itoa(c.failed))
		case c.running > 0:
			return locales.PhSpaceRunningCount(cx, strconv.Itoa(c.running))
		case c.unread > 0:
			return locales.PhSpaceUnreadCount(cx, strconv.Itoa(c.unread))
		default:
			return ""
		}
	}
	return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Margin: core.Edges{Top: 4}, Padding: core.Edges{Right: 4}}, Children: []core.Node{
		base.Button{
			TestID: "sidebar-host-toggle-" + id, LabelFunc: func() string { return sidebar.HostGroupLabel(cx, item()) }, Expanded: func() bool { return !folded() }, Disabled: empty, OnPress: func(core.PressEvent) { app.Shell.FoldHost(id, !core.Untracked(cx, folded)) },
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, MinHeight: core.Pt(phoneHeadHeight), FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0), Padding: core.Edges{Left: phone.Inset}},
			StyleFunc: func() core.Style {
				style := core.Style{Active: &core.Style{Opacity: core.Alpha(.7)}, FocusVisible: ui.FocusRing(-2)}
				if item().Offline {
					style.Opacity = core.Alpha(.5)
				}
				return style
			},
			Children: []core.Node{
				phoneHostTile(name, func() string { return item().Color }),
				phone.Label(name, phone.TypeName.Merge(core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}), colors.Text, 1),
				core.Show{When: func() bool { return !empty() }, Then: func(cx *core.Scope) core.Node {
					return core.Group{
						phone.Label(func() string { return strconv.Itoa(len(item().Workspaces)) }, phone.TypeBody.Merge(core.Style{FontVariant: core.FontTabularNums, FlexShrink: core.NoShrink}), colors.Faint, 1),
						core.Show{When: func() bool { return status() != "" }, Then: func(cx *core.Scope) core.Node {
							return phone.Label(status, phone.TypeMeta.Merge(core.Style{FontWeight: ui.Semibold, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}), func() core.Color {
								if item().Offline {
									return colors.Faint()
								}
								return countsTone(colors, hostCounts())
							}, 1)
						}},
						core.Show{When: folded, Then: func(cx *core.Scope) core.Node {
							return core.Group{theme.Icon(lucide.ChevronRight, 16, colors.Faint), sidebar.StatusGlyph(cx, "sidebar-host-status-"+id, func() state.AttentionKind { return sidebar.HostGroupKind(app, item()) }, colors.Faint)}
						}, Else: func(cx *core.Scope) core.Node {
							return theme.Icon(lucide.ChevronDown, 16, colors.Faint)
						}},
					}
				}},
			},
		},
		phone.IconButton{TestID: "sidebar-host-new-" + id, Icon: lucide.Plus, Label: func() string { return locales.PhWorkNewSession(cx) + ", " + name() }, Tint: colors.Muted, Disabled: func() bool { return item().Offline }, OnPress: func() { app.StartWorkOn(id) }},
	}}
}

// phoneHostRows are the workspaces of another computer, each showing its concrete task title, live status, and one-tap open.
func phoneHostRows(cx *core.Scope, app *state.AppState, host func() state.HostGroup, idx *sidebar.SidebarIndex, onDismiss func()) core.Node {
	colors := phone.ColorsOf(cx)
	now := idx.Now
	return motion.Near[state.HostWorkspace, string]{
		Items: func() []state.HostWorkspace { return host().Workspaces }, Key: func(hw state.HostWorkspace) string { return hw.Workspace.ID }, Equal: state.EqualHostWorkspace, Height: phoneRowHeight,
		Row: func(cx *core.Scope, item func() state.HostWorkspace) core.Node {
			key := item().HostID + "-" + item().Workspace.ID
			canMirror := func() bool { return app.Mirror.CanMirror(item().ServerID) }
			menuOpen := core.NewSignal(cx, false)
			kind := func() state.AttentionKind {
				k, _ := app.HostWorkspaceAttention(item())
				return k
			}
			sessionInfo := core.NewMemo(cx, func() struct {
				title, provider string
				updatedAt       time.Time
			} {
				t, p, at := hostWorkspaceSession(app, item())
				return struct {
					title, provider string
					updatedAt       time.Time
				}{title: t, provider: p, updatedAt: at}
			}).Get
			title := func() string {
				w := item().Workspace
				return cmp.Or(state.WorkTitle(w, sessionInfo().title), w.Branch, w.ID)
			}
			blocked := func() bool { return stuck(kind(), app.HostWorkspaceBlocked(item())) }
			unread := func() bool { return kind() == state.AttentionReady && !blocked() }
			statusWord := func() string {
				if blocked() {
					return locales.TaskBoardBlocked(cx)
				}
				switch k := kind(); k {
				case state.AttentionPermission, state.AttentionQuestion, state.AttentionUsageLimited, state.AttentionFailed, state.AttentionWorking:
					return theme.AttentionLabel(cx, k)
				}
				if at := sessionInfo().updatedAt; !at.IsZero() {
					return phoneAge(cx, now.Get())(max(now.Get().Sub(at), 0))
				}
				return ""
			}
			statusTint := func() core.Color {
				if blocked() {
					return colors.Waiting()
				}
				switch kind() {
				case state.AttentionPermission, state.AttentionQuestion:
					return colors.Waiting()
				case state.AttentionFailed:
					return colors.Danger()
				case state.AttentionWorking, state.AttentionUsageLimited:
					return colors.Up()
				case state.AttentionReady:
					return colors.Unread()
				default:
					return colors.Faint()
				}
			}
			word := phone.Label(statusWord, core.Style{LineHeight: 20, FlexShrink: core.NoShrink, FontVariant: core.FontTabularNums}, nil, 1)
			word.StyleFunc = func() core.Style {
				weight := ui.Regular
				if blocked() {
					weight = ui.Semibold
				}
				switch kind() {
				case state.AttentionPermission, state.AttentionQuestion, state.AttentionUsageLimited, state.AttentionFailed, state.AttentionWorking, state.AttentionReady:
					weight = ui.Semibold
				}
				return core.Style{Color: statusTint(), FontSize: 13, FontWeight: weight}
			}
			hostColor := func() string {
				if c := host().Color; c != "" {
					return c
				}
				return theme.DeriveIdentityName(item().HostName)
			}
			lead := phone.TileAvatar{
				Project:  func() string { return cmp.Or(item().Workspace.ProjectID, item().HostName) },
				Provider: func() string { return sessionInfo().provider },
				Tint:     func() core.Color { return theme.IdentityFill(hostColor()) },
				Size:     phoneAvatar,
				Badge:    func() phone.Badge { return badgeOfKind(kind(), false, false) },
				Behind:   colors.Surface,
			}
			add := func() int {
				if st := item().Workspace.CheckoutStatus; st != nil {
					return st.Additions
				}
				return 0
			}
			del := func() int {
				if st := item().Workspace.CheckoutStatus; st != nil {
					return st.Deletions
				}
				return 0
			}
			return core.Group{motion.ContextMenu{
				Open: func() bool { return menuOpen.Get() && canMirror() }, OnOpenChange: func(o bool, _ base.Reason) { menuOpen.Set(o) },
				Trigger: base.Button{
					TestID:      "host-ws-row-" + key,
					LabelFunc:   func() string { return phone.Spoken(title(), statusWord(), item().HostName) },
					OnPress:     func(core.PressEvent) { app.OpenHostWorkspace(item()); onDismiss() },
					OnLongPress: func(core.PressEvent) { menuOpen.Set(canMirror()) },
					Style:       core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10, MinHeight: core.Pt(phoneRowHeight), Padding: core.Edges{Top: 8, Left: phoneCardPad, Right: 10, Bottom: 8}},
					StyleFunc: func() core.Style {
						return core.Style{Active: &core.Style{Background: colors.Inset()}, FocusVisible: ui.FocusRing(-2)}
					},
					Children: []core.Node{
						lead,
						core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0), Gap: 2}, Children: []core.Node{
							core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6}, Children: []core.Node{
								phone.Label(title, phone.TypeBody.Merge(core.Style{FontWeight: ui.Medium, FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}), colors.Text, 1),
								core.Show{When: unread, Then: func(*core.Scope) core.Node {
									return core.View{Style: core.Style{Width: core.Pt(7), Height: core.Pt(7), CornerRadius: 3.5, FlexShrink: core.NoShrink}, StyleFunc: theme.Filled(colors.Unread)}
								}},
								core.Show{When: func() bool { return statusWord() != "" }, Then: func(*core.Scope) core.Node { return word }},
							}},
							core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, MinHeight: core.Pt(18)}, Children: []core.Node{
								phone.Label(func() string { return item().Workspace.Branch }, phone.TypeMono.Merge(core.Style{LineHeight: 18, FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}), colors.Faint, 1),
								core.Show{When: func() bool { return add() > 0 }, Then: func(*core.Scope) core.Node {
									return phone.Label(func() string { return "+" + strconv.Itoa(add()) }, phone.TypeMono.Merge(core.Style{LineHeight: 18, FlexShrink: core.NoShrink}), colors.AddText, 1)
								}},
								core.Show{When: func() bool { return del() > 0 }, Then: func(*core.Scope) core.Node {
									return phone.Label(func() string { return "−" + strconv.Itoa(del()) }, phone.TypeMono.Merge(core.Style{LineHeight: 18, FlexShrink: core.NoShrink}), colors.DelText, 1)
								}},
							}},
						}},
						phone.Push(cx),
					},
				},
				// A workspace of a host the local daemon is linked to can be mirrored into a checkout on this machine.
				Children: []core.Node{motion.MenuItem{TestID: "host-ws-mirror-" + key, TextFunc: func() string { return locales.WorkspaceMirrorAction(cx) }, Icon: lucide.FolderSync, OnSelect: func() {
					w := item()
					app.Mirror.Open(state.MirrorSource{ServerID: w.ServerID, HostName: w.HostName, Workspace: w.Workspace})
				}}},
			}, phoneRule(cx, func() core.Points { return phoneRowTextEdge })}
		},
	}
}

// phoneEmpty stands in for the list while there is no workspace, or while what the user narrowed it to leaves none.
func phoneEmpty(cx *core.Scope, app *state.AppState, statusFilter *core.Signal[spaceStatus], projectFilter *core.Signal[string]) core.Node {
	narrowed := func() bool {
		return app.SidebarFilter.Get() != "" || app.SelectedLabelID.Get() != "" || len(app.Shell.HiddenProvenance.Get()) > 0 || statusFilter.Get() != spaceStatusAll || projectFilter.Get() != ""
	}
	return core.Show{When: func() bool {
		return app.ShowArchived.Get() || narrowed() && (len(app.Workspaces.Get()) > 0 || len(app.FleetHosts("")) > 0)
	}, Then: func(cx *core.Scope) core.Node {
		return phone.EmptyList(cx, lucide.Layers, func() string {
			if narrowed() {
				return locales.TerminalFindNoMatches(cx)
			}
			return locales.ProjectsArchivedEmpty(cx)
		})
	}, Else: func(cx *core.Scope) core.Node {
		return core.Show{When: func() bool { return phone.Online(app) }, Then: func(cx *core.Scope) core.Node {
			return phone.EmptyList(cx, lucide.Layers, func() string { return locales.SidebarNoWorkspaces(cx) },
				phone.Button{TestID: "sidebar-empty-new", Text: func() string { return locales.NewWorkspace(cx) }, OnPress: func() { navigation.Of(app.Shell).ComposeOpen.Set(true) }},
				phone.Button{TestID: "sidebar-empty-demo", Kind: phone.Plain, Text: func() string { return locales.WelcomeStartDemo(cx) }, OnPress: app.CreateDemoWorkspace},
			)
		}, Else: func(cx *core.Scope) core.Node { return phone.Unreached(cx, app) }}
	}}
}

// phoneLabelFilter names the label the list is filtered by and clears it.
func phoneLabelFilter(cx *core.Scope, app *state.AppState) core.Node {
	return core.Show{When: func() bool { _, ok := app.SelectedLabel(); return ok }, Then: func(cx *core.Scope) core.Node {
		colors := phone.ColorsOf(cx)
		label := func() protocol.WorkspaceLabel { l, _ := app.SelectedLabel(); return l }
		return core.View{TestID: "sidebar-label-filter", Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, MinHeight: core.Pt(phone.Target), Padding: core.Edges{Left: phone.Inset, Right: 4}, FlexShrink: core.NoShrink, Width: core.Pct(100), MaxWidth: core.Pt(phone.MaxWidth), AlignSelf: core.AlignCenter}, Children: []core.Node{
			phone.Swatch(func() core.Color { return theme.IdentityFill(label().Color) }),
			phone.Label(func() string { return label().Name }, phone.TypeButton.Merge(core.Style{FontWeight: ui.Medium, FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}), colors.Text, 1),
			phone.IconButton{TestID: "sidebar-label-filter-clear", Icon: lucide.X, Size: 20, Label: func() string { return locales.SidebarClearLabelFilter(cx) }, OnPress: func() { app.FilterByLabel("") }},
		}}
	}}
}

// phoneSelection acts on the rows being selected, over the tab bar.
func phoneSelection(cx *core.Scope, app *state.AppState, order func() []string, end func()) core.Node {
	sh := app.Shell
	colors := phone.ColorsOf(cx)
	off := func() bool { return !phone.Online(app) || !sh.SelectionActive() }
	button := func(id string, icon phone.Icon, label func() string, disabled func() bool, press func()) core.Node {
		return phone.IconButton{TestID: id, Icon: icon, Label: label, Disabled: disabled, OnPress: press}
	}
	bar := core.Style{Direction: core.Row, AlignItems: core.AlignCenter, MinHeight: core.Pt(52), Padding: core.Edges{Left: phone.Inset, Right: 4}, FlexShrink: core.NoShrink}
	look := func() core.Style { return phone.GlassStyle(cx, colors) }
	if phone.SystemBars(cx) {
		bar = bar.Merge(core.Style{Margin: core.Edges{Left: phone.DeckInset, Right: phone.DeckInset, Bottom: 8}}).Merge(phone.Rounded(26))
	} else {
		bar.PaddingEnv, bar.Borders = core.EnvEdges{Bottom: core.EnvSafeArea}, core.Edges{Top: 1}
		look = func() core.Style {
			return core.Style{Background: colors.Inset(), BorderColors: core.EdgeColors{Top: colors.Line()}}
		}
	}
	return core.View{TestID: "sidebar-selection-bar", Style: bar, StyleFunc: look, Children: []core.Node{
		phone.Label(func() string { return locales.ShellSelectedCount(cx, len(sh.SelectedWorkspaceIDs.Get())) }, phone.TypeButton.Merge(core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}), colors.Text, 1),
		button("btn-selection-all", lucide.CheckCheck, func() string { return locales.ShellSelectAll(cx) }, nil, func() { sh.SelectAllWorkspaces(core.Untracked(cx, order)) }),
		sidebar.SelectionMenu(cx, app, core.View{Style: core.Style{Width: core.Pt(phone.Target), Height: core.Pt(phone.Target), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}, Children: []core.Node{theme.Icon(lucide.Ellipsis, 22, colors.Muted)}}),
		button("btn-selection-archive", lucide.Archive, func() string { return locales.ShellArchiveSelected(cx, len(sh.SelectedWorkspaceIDs.Get())) }, off, func() { sh.RequestArchiveWorkspaces(sh.SelectedWorkspaceIDs.GetUntracked()) }),
		core.Show{When: func() bool { return len(sh.ActiveDescendants(sh.SelectedWorkspaceIDs.Get())) > 0 }, Then: func(cx *core.Scope) core.Node {
			return button("btn-selection-archive-tree", lucide.FolderTree, func() string { return locales.ShellArchiveWithDescendants(cx) }, off, func() { sh.RequestArchiveWithDescendants(sh.SelectedWorkspaceIDs.GetUntracked()) })
		}},
		button("btn-selection-clear", lucide.X, func() string { return locales.ActionCancel(cx) }, nil, end),
	}}
}

func phoneHintShown(app *state.AppState) bool {
	return app.Shell.SidebarProjectHint.Get() && app.Shell.GroupingNow() != state.SidebarGroupProject
}

// phoneNotices are what the computer has to say over the list: it runs short of memory, disk or CPU, its daemon has an update pending, or the list can be grouped by project as it was.
func phoneNotices(cx *core.Scope, app *state.AppState) core.Node {
	return core.Group{
		core.Show{When: func() bool { return hostview.PressureShown(app) }, Then: func(cx *core.Scope) core.Node { return pages.PhonePressureLine(cx, app) }},
		core.Show{When: func() bool { return sidebar.UpdateShown(app) }, Then: func(cx *core.Scope) core.Node { return phoneUpdate(cx, app) }},
		core.Show{When: app.Topics.OfferShown, Then: func(cx *core.Scope) core.Node { return phoneTopicOffer(cx, app) }},
		core.Show{When: func() bool { return phoneHintShown(app) }, Then: func(cx *core.Scope) core.Node {
			sh := app.Shell
			return core.View{TestID: "sidebar-project-hint", Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Padding: core.Edges{Right: 4}}, Children: []core.Node{
				core.View{Style: phone.Fill, Children: []core.Node{phone.ActionRow{TestID: "sidebar-project-hint-apply", Icon: lucide.FolderGit2, Text: func() string { return locales.SidebarProjectHint(cx) }, OnPress: func() { sh.AnswerProjectHint(true) }}}},
				phone.IconButton{TestID: "sidebar-project-hint-dismiss", Icon: lucide.X, Size: 20, Label: func() string { return locales.ActionClose(cx) }, OnPress: func() { sh.AnswerProjectHint(false) }},
			}}
		}},
	}
}

// phoneTopicOffer says that a model can sort the list by topic and what it reads, and then that it is at it.
func phoneTopicOffer(cx *core.Scope, app *state.AppState) core.Node {
	colors := phone.ColorsOf(cx)
	return phone.Notice{TestID: "sidebar-topic-offer", Title: func() string { return locales.ShellGroupByTopic(cx) }, Icon: lucide.Shapes, Tint: colors.Muted, End: core.Show{When: func() bool { return !app.Topics.On() }, Then: func(cx *core.Scope) core.Node {
		return phone.IconButton{TestID: "sidebar-topic-by-hand", Icon: lucide.X, Size: 20, Label: func() string { return locales.ActionClose(cx) }, OnPress: func() { _ = app.Topics.ByHand.Set(true) }}
	}}, Children: []core.Node{
		core.Text{ContentFunc: func() string { return sidebar.TopicOfferText(cx, app) }, Style: phone.TypeBody.Merge(core.Style{Margin: core.Edges{Top: -8, Bottom: 3}}), StyleFunc: theme.Colored(colors.Muted)},
		core.Show{When: func() bool { return !app.Topics.On() }, Then: func(cx *core.Scope) core.Node {
			return core.View{Style: core.Style{Direction: core.Row, Margin: core.Edges{Left: -8}}, Children: []core.Node{phone.TextAction(cx, "sidebar-topic-turn-on", func() string { return locales.TopicTurnOn(cx) }, func() { app.Topics.SetOn(cx, true) })}}
		}},
	}}
}

// phoneUpdate says what the local daemon's pending update waits for, with a Restart now, or how it failed.
func phoneUpdate(cx *core.Scope, app *state.AppState) core.Node {
	colors := phone.ColorsOf(cx)
	return phone.Notice{TestID: "daemon-update-notice", Title: func() string { return sidebar.UpdateTitle(cx, app) }, Icon: func() *core.SVG {
		if sidebar.UpdateFailed(app) {
			return lucide.TriangleAlert()
		}
		return lucide.RefreshCw()
	}, Tint: func() core.Color {
		if sidebar.UpdateFailed(app) {
			return colors.Danger()
		}
		return colors.Muted()
	}, End: core.Show{When: func() bool { return sidebar.UpdateFailed(app) }, Then: func(cx *core.Scope) core.Node {
		return phone.IconButton{TestID: "daemon-update-dismiss", Icon: lucide.X, Size: 20, Label: func() string { return locales.DaemonUpdateDismiss(cx) }, OnPress: app.DismissDaemonUpdate}
	}}, Children: []core.Node{
		core.Text{TestID: "daemon-update-detail", ContentFunc: func() string { return sidebar.UpdateDetail(cx, app) }, Style: phone.TypeBody.Merge(core.Style{Margin: core.Edges{Top: -8, Bottom: 3}}), StyleFunc: theme.Colored(colors.Muted)},
		core.Show{When: func() bool { return sidebar.UpdateCanRestart(app) }, Then: func(cx *core.Scope) core.Node {
			return core.View{Style: core.Style{Direction: core.Row, Margin: core.Edges{Left: -8}}, Children: []core.Node{phone.TextAction(cx, "daemon-update-restart-now", func() string { return locales.DaemonUpdateRestartNow(cx) }, func() { sidebar.RestartForUpdate(app) })}}
		}},
	}}
}
