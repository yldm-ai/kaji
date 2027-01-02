package screens

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/sidebar"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/internal/ui/workspace"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type ArenaGroupView struct {
	GroupID string
	Prompt  string
	Lanes   []protocol.Workspace
}

// ArenaGroups puts the workspaces that work on the same prompt side by side, without the archived ones. Groups and lanes keep the order of all.
func ArenaGroups(all []protocol.Workspace) []ArenaGroupView {
	var out []ArenaGroupView
	index := map[string]int{}
	for _, w := range all {
		id := w.ArenaGroupID
		if id == "" || w.Archived {
			continue
		}
		i, ok := index[id]
		if !ok {
			i = len(out)
			index[id] = i
			out = append(out, ArenaGroupView{GroupID: id, Prompt: w.ArenaPrompt})
		}
		out[i].Lanes = append(out[i].Lanes, w)
	}
	return out
}

type fleetKPI struct {
	running   int
	attention int
	review    int
	done      int
	ports     int
}

// fleetWSStats holds pre-aggregated non-archived session stats for one workspace so sorting, KPIs, lanes, and Kanban columns avoid O(N*M) scans over app.Sessions.
type fleetWSStats struct {
	total        int
	running      int
	attention    int
	hasCompleted bool
	rank         int // 0=needsInput, 1=running/initializing, 2=other active session, 3=none
	// title is that of the newest session that is neither a subagent nor a side chat, as in the sidebar.
	title   string
	titleAt time.Time
}

// add counts a, which is not archived, under the state that the control digest gives it, so one that asks in the middle of its turn counts once, as waiting.
func (st *fleetWSStats) add(a *protocol.SessionSnapshot) {
	st.total++
	if a.ParentSessionID == "" && a.SideChatOf == "" && (st.title == "" || a.UpdatedAt.After(st.titleAt)) {
		st.title, st.titleAt = a.Title, a.UpdatedAt
	}
	switch protocol.SessionHookState(*a) {
	case protocol.HookStateNeedsInput, protocol.HookStateBlocked:
		st.attention++
		st.rank = 0
	case protocol.HookStateRunning:
		st.running++
		st.rank = min(st.rank, 1)
	default:
		st.rank = min(st.rank, 2)
	}
	if a.LastSequence > 0 && a.Status == protocol.SessionStatusIdle {
		st.hasCompleted = true
	}
}

func fillFleetSessionStats(out map[string]fleetWSStats, sessions []protocol.SessionSnapshot) {
	lastWS := ""
	hasLast := false
	var lastStat fleetWSStats
	flush := func() {
		if hasLast {
			out[lastWS] = lastStat
			hasLast = false
		}
	}
	for i := range sessions {
		a := &sessions[i]
		if a.Archived {
			continue
		}
		wsID := a.WorkspaceID
		if !hasLast || wsID != lastWS {
			flush()
			st, ok := out[wsID]
			if !ok {
				st.rank = 3
			}
			lastWS = wsID
			lastStat = st
			hasLast = true
		}
		lastStat.add(a)
	}
	flush()
}

func BuildFleetSessionStats(sessions []protocol.SessionSnapshot) map[string]fleetWSStats {
	out := make(map[string]fleetWSStats, len(sessions)/2+1)
	fillFleetSessionStats(out, sessions)
	return out
}

// settleFleetTitles forgets when the sessions behind the titles changed last, so that a session at work does not render its lane again with each update.
func settleFleetTitles(stats map[string]fleetWSStats) {
	for id, st := range stats {
		if !st.titleAt.IsZero() {
			st.titleAt = time.Time{}
			stats[id] = st
		}
	}
}

func effectiveBoardStatusFromStat(app *state.AppState, ws protocol.Workspace, st fleetWSStats) protocol.WorkspaceBoardStatus {
	if card, ok := app.Boards.CardForWorkspace(ws); ok {
		return card.Status
	}
	if ws.BoardStatus != "" {
		return ws.BoardStatus
	}
	if st.attention > 0 {
		return protocol.BoardInReview
	}
	if st.running > 0 {
		return protocol.BoardInProgress
	}
	if st.hasCompleted || (ws.CheckoutStatus != nil && ws.CheckoutStatus.Dirty) {
		return protocol.BoardInReview
	}
	return protocol.BoardTodo
}

type fleetWorkspace struct {
	HostID    string // "" for the active host
	HostName  string
	HostColor string
	Offline   bool
	Workspace protocol.Workspace
}

func (fw fleetWorkspace) Key() string {
	if fw.HostID == "" {
		return fw.Workspace.ID
	}
	return state.RemoteHostKey(fw.HostID, fw.Workspace.ID)
}

func equalFleetWorkspace(a, b fleetWorkspace) bool {
	return a.HostID == b.HostID &&
		a.HostName == b.HostName &&
		a.HostColor == b.HostColor &&
		a.Offline == b.Offline &&
		state.EqualWorkspace(a.Workspace, b.Workspace)
}

func fleetWorkspacesListEqual(a, b []fleetWorkspace) bool {
	return slices.EqualFunc(a, b, equalFleetWorkspace)
}

type fleetArenaGroup struct {
	GroupID string
	Prompt  string
	Lanes   []fleetWorkspace
}

func equalFleetArenaGroup(a, b fleetArenaGroup) bool {
	return a.GroupID == b.GroupID && a.Prompt == b.Prompt && fleetWorkspacesListEqual(a.Lanes, b.Lanes)
}

func fleetArenaGroupsEqual(a, b []fleetArenaGroup) bool {
	return slices.EqualFunc(a, b, equalFleetArenaGroup)
}

func buildFleetArenaGroups(all []fleetWorkspace) []fleetArenaGroup {
	var out []fleetArenaGroup
	index := map[string]int{}
	for _, fw := range all {
		id := fw.Workspace.ArenaGroupID
		if id == "" || fw.Workspace.Archived || fw.Offline {
			continue
		}
		key := id
		if fw.HostID != "" {
			key = state.RemoteHostKey(fw.HostID, id)
		}
		i, ok := index[key]
		if !ok {
			i = len(out)
			index[key] = i
			out = append(out, fleetArenaGroup{GroupID: key, Prompt: fw.Workspace.ArenaPrompt})
		}
		out[i].Lanes = append(out[i].Lanes, fw)
	}
	return out
}

func fillFleetHostSessionStats(out map[string]fleetWSStats, hostID string, sessions []protocol.SessionSnapshot) {
	if hostID == "" {
		fillFleetSessionStats(out, sessions)
		return
	}
	for i := range sessions {
		a := &sessions[i]
		if a.Archived {
			continue
		}
		key := state.RemoteHostKey(hostID, a.WorkspaceID)
		st, ok := out[key]
		if !ok {
			st.rank = 3
		}
		st.add(a)
		out[key] = st
	}
}

func effectiveFleetBoardStatus(app *state.AppState, fw fleetWorkspace, st fleetWSStats) protocol.WorkspaceBoardStatus {
	if fw.HostID == "" {
		return effectiveBoardStatusFromStat(app, fw.Workspace, st)
	}
	if fw.Workspace.BoardStatus != "" {
		return fw.Workspace.BoardStatus
	}
	if st.attention > 0 {
		return protocol.BoardInReview
	}
	if st.running > 0 {
		return protocol.BoardInProgress
	}
	if st.hasCompleted || (fw.Workspace.CheckoutStatus != nil && fw.Workspace.CheckoutStatus.Dirty) {
		return protocol.BoardInReview
	}
	return protocol.BoardTodo
}

func openFleetWorkspace(app *state.AppState, fw fleetWorkspace) {
	if fw.HostID == "" {
		app.SelectWorkspace(fw.Workspace.ID)
		return
	}
	app.OpenHostWorkspace(state.HostWorkspace{
		HostID:    fw.HostID,
		HostName:  fw.HostName,
		HostColor: fw.HostColor,
		Workspace: fw.Workspace,
	})
}

// EffectiveBoardStatusWith matches app.EffectiveBoardStatus using pre-aggregated per-workspace session stats in O(1).
func EffectiveBoardStatusWith(app *state.AppState, ws protocol.Workspace, stats map[string]fleetWSStats) protocol.WorkspaceBoardStatus {
	return effectiveBoardStatusFromStat(app, ws, stats[ws.ID])
}

func fleetWorkspacesEqual(a, b []protocol.Workspace) bool {
	return slices.EqualFunc(a, b, state.EqualWorkspace)
}

func arenaGroupsEqual(a, b []ArenaGroupView) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].GroupID != b[i].GroupID || a[i].Prompt != b[i].Prompt || !fleetWorkspacesEqual(a[i].Lanes, b[i].Lanes) {
			return false
		}
	}
	return true
}

func boardStatusLabel(cx *core.Scope, st protocol.WorkspaceBoardStatus) string {
	switch st {
	case protocol.BoardTodo:
		return locales.BoardTodo(cx)
	case protocol.BoardInProgress:
		return locales.BoardInProgress(cx)
	case protocol.BoardInReview:
		return locales.BoardInReview(cx)
	case protocol.BoardDone:
		return locales.BoardDone(cx)
	default:
		return locales.BoardTodo(cx)
	}
}

func boardStatusColor(cx *core.Scope, st protocol.WorkspaceBoardStatus) core.Color {
	dark := cx.Dark()
	switch st {
	case protocol.BoardInProgress:
		return theme.DotRunning(dark)
	case protocol.BoardInReview:
		return theme.DotWarning(dark)
	case protocol.BoardDone:
		return theme.DotSuccess(dark)
	default:
		return ui.ColorsOf(cx).Muted()
	}
}

// FleetScreen renders Orca's Session Fleet Dashboard + Parallel Worktree Arena comparison + 4-column Kanban Board.
func FleetScreen(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)

	// Refresh live listening ports when opening the Fleet screen.
	app.FollowListeningPorts(cx, func() bool { return app.ActiveNav.Get() == state.NavFleet })

	type fleetStatsSnapshot struct {
		rev  uint64
		byWS map[string]fleetWSStats
	}
	var (
		prevSnap     fleetStatsSnapshot
		statsScratch map[string]fleetWSStats
	)
	wsSessionStatsSnap := core.NewMemoFunc(cx, func() fleetStatsSnapshot {
		sessions := app.Sessions.Get()
		remotes := app.RemoteHosts()
		if prevSnap.byWS == nil {
			byWS := BuildFleetSessionStats(sessions)
			for i := range remotes {
				if remotes[i].Status == state.RemoteOffline {
					continue
				}
				fillFleetHostSessionStats(byWS, remotes[i].ID, remotes[i].Sessions)
			}
			settleFleetTitles(byWS)
			prevSnap = fleetStatsSnapshot{rev: 1, byWS: byWS}
			return prevSnap
		}
		if statsScratch == nil {
			statsScratch = make(map[string]fleetWSStats, len(prevSnap.byWS))
		} else {
			clear(statsScratch)
		}
		fillFleetSessionStats(statsScratch, sessions)
		for i := range remotes {
			if remotes[i].Status == state.RemoteOffline {
				continue
			}
			fillFleetHostSessionStats(statsScratch, remotes[i].ID, remotes[i].Sessions)
		}
		settleFleetTitles(statsScratch)
		if maps.Equal(statsScratch, prevSnap.byWS) {
			return prevSnap
		}
		next := make(map[string]fleetWSStats, len(statsScratch))
		maps.Copy(next, statsScratch)
		prevSnap = fleetStatsSnapshot{rev: prevSnap.rev + 1, byWS: next}
		return prevSnap
	}, func(a, b fleetStatsSnapshot) bool { return a.rev == b.rev })
	wsSessionStats := func() map[string]fleetWSStats { return wsSessionStatsSnap.Get().byWS }

	type keyedFleetStat struct {
		sig  *core.Signal[fleetWSStats]
		refs int
	}
	rowStatSigs := make(map[string]*keyedFleetStat, 64)
	cx.Effect(func() {
		stats := wsSessionStats()
		for wsID, entry := range rowStatSigs {
			next := stats[wsID]
			if entry.sig.GetUntracked() != next {
				entry.sig.Set(next)
			}
		}
	})
	rowStatsFor := func(rowScope *core.Scope, wsID string) func() fleetWSStats {
		entry := rowStatSigs[wsID]
		if entry == nil {
			initial := core.Untracked(cx, wsSessionStats)[wsID]
			entry = &keyedFleetStat{sig: core.NewSignal(cx, initial)}
			rowStatSigs[wsID] = entry
		}
		entry.refs++
		rowScope.Cleanup(func() {
			entry.refs--
			if entry.refs == 0 && rowStatSigs[wsID] == entry {
				delete(rowStatSigs, wsID)
			}
		})
		return entry.sig.Get
	}

	activeWorkspaces := core.NewMemoFunc(cx, func() []fleetWorkspace {
		local := app.Workspaces.Get()
		remotes := app.RemoteHosts()
		stats := wsSessionStats()
		total := len(local)
		for i := range remotes {
			total += len(remotes[i].Workspaces)
		}
		all := make([]fleetWorkspace, 0, total)
		for i := range local {
			if local[i].Archived {
				continue
			}
			all = append(all, fleetWorkspace{Workspace: local[i]})
		}
		for i := range remotes {
			h := &remotes[i]
			offline := h.Status == state.RemoteOffline
			for j := range h.Workspaces {
				if h.Workspaces[j].Archived {
					continue
				}
				all = append(all, fleetWorkspace{
					HostID:    h.ID,
					HostName:  h.Name,
					HostColor: h.Color,
					Offline:   offline,
					Workspace: h.Workspaces[j],
				})
			}
		}
		type wsRankKey struct {
			idx  int
			rank int
			sec  int64
			nsec int32
		}
		keys := make([]wsRankKey, len(all))
		for i := range all {
			r := 3
			if all[i].Offline {
				r = 4
			} else if st, ok := stats[all[i].Key()]; ok {
				r = st.rank
			}
			t := all[i].Workspace.UpdatedAt
			keys[i] = wsRankKey{idx: i, rank: r, sec: t.Unix(), nsec: int32(t.Nanosecond())}
		}
		slices.SortStableFunc(keys, func(a, b wsRankKey) int {
			if a.rank != b.rank {
				if a.rank < b.rank {
					return -1
				}
				return 1
			}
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
		out := make([]fleetWorkspace, len(keys))
		for i, k := range keys {
			out[i] = all[k.idx]
		}
		return out
	}, fleetWorkspacesListEqual)

	arenaGroups := core.NewMemoFunc(cx, func() []fleetArenaGroup {
		return buildFleetArenaGroups(activeWorkspaces.Get())
	}, fleetArenaGroupsEqual)

	kpiCounts := core.NewMemo(cx, func() fleetKPI {
		var k fleetKPI
		stats := wsSessionStats()
		for _, st := range stats {
			k.attention += st.attention
			k.running += st.running
		}
		for _, fw := range activeWorkspaces.Get() {
			if fw.Offline {
				continue
			}
			switch effectiveFleetBoardStatus(app, fw, stats[fw.Key()]) {
			case protocol.BoardInReview:
				k.review++
			case protocol.BoardDone:
				k.done++
			}
		}
		k.ports = len(app.ListeningPorts.Get())
		return k
	})

	isCompact := compactMemo(cx)
	showObservatory := core.NewMemo(cx, func() bool {
		return !isCompact.Get() && !app.Workbench() && app.FleetViewMode.Get() == "lanes" && cx.Env().Window().Height >= 760
	})

	// kpiCard is one counter; one with a Home section opens Home on that section alone (HomeState.Filter).
	kpiCard := func(testID string, icon func() *core.SVG, label func() string, val func() string, accent func() core.Color, homeSection string) core.Node {
		style := core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(88), AlignItems: core.AlignCenter, Gap: 5, Padding: core.Symmetric(8, 2), CornerRadius: 24}
		styleFunc := func() core.Style {
			if homeSection != "" {
				return core.Style{Hover: &core.Style{Background: ui.Alpha(accent(), .13)}}
			}
			return core.Style{}
		}
		children := []core.Node{
			motion.Crest(icon, 46, func() bool { return val() != "0" }),
			theme.Textf(val, 23, ui.Semibold, accent),
			core.Text{ContentFunc: label, MaxLines: 2, Style: core.Style{TextAlign: core.TextAlignCenter, FontSize: 12}, StyleFunc: theme.Colored(colors.Text)},
		}
		if core.Untracked(cx, isCompact.Get) {
			style, children = Pages.Use(cx).Counter(cx, label, val, accent, homeSection)
			styleFunc = nil
		}
		if homeSection == "" {
			return core.View{TestID: testID, Style: style, StyleFunc: styleFunc, Children: children}
		}
		return motion.Button{
			TestID:    testID,
			LabelFunc: func() string { return label() + " " + val() },
			OnPress:   func(core.PressEvent) { app.Home.ShowFiltered(homeSection) },
			Style:     style,
			StyleFunc: styleFunc,
			Children:  children,
		}
	}

	viewTab := func(testID, mode string, icon func() *core.SVG, label func() string) core.Node {
		selected := func() bool { return app.FleetViewMode.Get() == mode }
		return motion.Button{
			TestID:    testID,
			LabelFunc: label,
			OnPress:   func(core.PressEvent) { app.FleetViewMode.Set(mode) },
			Style: core.Style{
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				Gap:          6,
				Padding:      core.Symmetric(5, 10),
				CornerRadius: 22,
			},
			StyleFunc: func() core.Style {
				if selected() {
					return core.Style{Background: colors.Now().Selection, Color: colors.Text()}
				}
				return core.Style{Color: colors.Muted()}
			},
			Children: []core.Node{
				motion.Crest(icon, 30, selected),
				core.Text{ContentFunc: label, Style: core.Style{FontSize: 12.5, FontWeight: core.FontWeightMedium}},
			},
		}
	}

	return core.View{
		TestID: "screen-fleet",
		Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0), Animated: motion.Swap(cx, func() {
			if app.FleetViewMode.Get() == "kanban" {
				app.Boards.ProjectID.Get()
				app.Boards.BoardID.Get()
				if isCompact.Get() {
					app.Boards.Column.Get()
				}
			}
		})},
		Children: []core.Node{
			ScreenHeader(cx, app, lucide.Telescope, func() string { return locales.NavFleet(cx) },
				core.Show{
					When: isCompact.Get,
					Then: func(cx *core.Scope) core.Node {
						return core.View{Style: core.Style{Margin: core.Edges{Right: 8}}, Children: []core.Node{motion.Action{
							TestID:   "btn-fleet-launch-arena-mobile",
							TextFunc: func() string { return locales.FleetLaunchArena(cx) },
							Icon:     lucide.GitFork,
							Variant:  ui.ButtonSecondary,
							Size:     ui.SizeSmall,
							OnPress:  func() { app.ArenaLauncherOpen.Set(true) },
						}}}
					},
				},
			),
			core.Scroll{
				Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
				Children: []core.Node{
					core.View{
						Style: core.Style{MaxWidth: core.Pt(1240), Width: core.Pct(100), AlignSelf: core.AlignCenter},
						StyleFunc: func() core.Style {
							if isCompact.Get() {
								return core.Style{Padding: core.Symmetric(12, 16), Gap: 12}
							}
							return core.Style{Padding: core.All(20), Gap: 16}
						},
						Children: []core.Node{
							core.Show{When: isCompact.Get, Then: func(cx *core.Scope) core.Node {
								return Pages.Use(cx).FleetMode(cx, app)
							}, Else: func(cx *core.Scope) core.Node {
								return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Wrap: core.Wrap, Gap: 10}, Children: []core.Node{
									core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Wrap: core.Wrap, Gap: 8, MaxWidth: core.Pct(100)}, Children: []core.Node{
										core.View{Style: core.Style{Direction: core.Row, Gap: 4}, Children: []core.Node{
											viewTab("fleet-tab-lanes", "lanes", lucide.Activity, func() string { return locales.FleetViewLanes(cx) }),
											viewTab("fleet-tab-kanban", "kanban", lucide.LayoutGrid, func() string { return locales.FleetViewKanban(cx) }),
										},
										},
										motion.Action{
											TestID:   "fleet-open-cleanup",
											TextFunc: func() string { return locales.FleetViewCleanup(cx) },
											Icon:     lucide.BrushCleaning,
											Variant:  ui.ButtonGhost,
											Size:     ui.SizeSmall,
											OnPress:  func() { app.OpenProjects(state.ProjectsTabCleanup) },
										},
										motion.Action{
											TestID:   "btn-fleet-launch-arena",
											TextFunc: func() string { return locales.FleetLaunchArena(cx) },
											Icon:     lucide.GitFork,
											Variant:  ui.ButtonPrimary,
											Size:     ui.SizeSmall,
											OnPress:  func() { app.ArenaLauncherOpen.Set(true) },
										},
									},
									},
								},
								}
							}},

							core.Show{When: showObservatory.Get, Then: func(cx *core.Scope) core.Node {
								return core.View{TestID: "observatory-telescope", Style: core.Style{AlignItems: core.AlignCenter, Gradients: []core.Gradient{core.RadialGradient(core.RGBA(0x52decc, .2), core.Transparent)}}, Children: []core.Node{motion.Miniature("observatory", 328, 176)}}
							}},
							// Status markers lead to the corresponding host queue where available.
							core.View{
								Style: core.Style{Direction: core.Row, Wrap: core.Wrap},
								StyleFunc: func() core.Style {
									if isCompact.Get() {
										return core.Style{}
									}
									return core.Style{Gap: 10}
								},
								Children: []core.Node{
									kpiCard("fleet-kpi-running", lucide.Play, func() string { return locales.FleetKpiRunning(cx) },
										func() string { return strconv.Itoa(kpiCounts.Get().running) },
										func() core.Color { return theme.DotRunning(cx.Dark()) }, state.HomeWorking),
									kpiCard("fleet-kpi-attention", lucide.ShieldAlert, func() string { return locales.FleetKpiAttention(cx) },
										func() string { return strconv.Itoa(kpiCounts.Get().attention) },
										func() core.Color { return theme.DotWarning(cx.Dark()) }, state.HomeNeedsYou),
									kpiCard("fleet-kpi-review", lucide.GitPullRequest, func() string { return locales.FleetKpiReview(cx) },
										func() string { return strconv.Itoa(kpiCounts.Get().review) },
										colors.Accent, state.HomeReady),
									kpiCard("fleet-kpi-done", lucide.Check, func() string { return locales.FleetKpiDone(cx) },
										func() string { return strconv.Itoa(kpiCounts.Get().done) },
										func() core.Color { return theme.DotSuccess(cx.Dark()) }, ""),
									kpiCard("fleet-kpi-ports", lucide.Globe, func() string { return locales.FleetKpiPorts(cx) },
										func() string { return strconv.Itoa(kpiCounts.Get().ports) },
										colors.Muted, ""),
								},
							},

							core.Show{When: isCompact.Get, Then: func(cx *core.Scope) core.Node {
								return Pages.Use(cx).Cleanup(cx, app)
							}},

							// Parallel Worktree Arena Comparison Groups (shown whenever parallel lanes exist)
							core.Show{
								When: func() bool { return len(arenaGroups.Get()) > 0 },
								Then: func(cx *core.Scope) core.Node {
									return core.View{
										TestID: "fleet-arena-section",
										Style:  core.Style{Gap: 10},
										Children: []core.Node{
											core.View{
												Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
												Children: []core.Node{
													theme.Icon(lucide.GitFork, 15, colors.Accent),
													theme.Textf(func() string { return locales.FleetArenaGroups(cx) }, 14, ui.Semibold, colors.Text),
												},
											},
											core.EachFunc(arenaGroups.Get, func(g fleetArenaGroup) string { return g.GroupID }, equalFleetArenaGroup,
												func(cx *core.Scope, item func() fleetArenaGroup, _ func() int) core.Node {
													g := item()
													return core.View{
														TestID: "arena-group-" + g.GroupID,
														Style:  core.Style{Gap: 10},
														StyleFunc: func() core.Style {
															if isCompact.Get() {
																return core.Style{}
															}
															return core.Style{Padding: core.All(14), CornerRadius: 12, BorderWidth: 1, Background: colors.Inset(), BorderColor: colors.Border()}
														},
														Children: []core.Node{
															core.View{
																Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8},
																Children: []core.Node{
																	core.Text{
																		Content:   g.Prompt,
																		MaxLines:  2,
																		Style:     core.Style{FontSize: 13.5, FontWeight: core.FontWeightSemibold, FlexGrow: 1, FlexShrink: core.Shrink(1)},
																		StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} },
																	},
																	motion.Badge{TextFunc: func() string { return locales.FleetArenaLaneCount(cx, len(item().Lanes)) }},
																},
															},
															core.View{
																Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 10},
																Children: []core.Node{
																	core.EachFunc(func() []fleetWorkspace { return item().Lanes }, func(fw fleetWorkspace) string { return fw.Key() }, equalFleetWorkspace,
																		func(cx *core.Scope, wItem func() fleetWorkspace, _ func() int) core.Node {
																			fw := wItem()
																			if fw.HostID == "" {
																				return ArenaLaneCard(cx, app, func() protocol.Workspace { return wItem().Workspace }, isCompact.Get, core.Group{}, func() { app.AdoptArenaWinner(wItem().Workspace.ID, true) })
																			}
																			return fleetRemoteArenaLaneCard(cx, app, wItem, isCompact.Get)
																		}),
																},
															},
														},
													}
												}),
										},
									}
								},
							},

							// Main Body: Active-First Lanes or 4-Column Kanban Board
							core.Show{
								When: func() bool { return app.FleetViewMode.Get() == "kanban" },
								Then: func(cx *core.Scope) core.Node {
									return fleetKanbanBoard(cx, app, activeWorkspaces.Get, wsSessionStats, isCompact.Get)
								},
								Else: func(cx *core.Scope) core.Node {
									return fleetActiveLanes(cx, app, activeWorkspaces.Get, rowStatsFor, isCompact.Get)
								},
							},
						},
					},
				},
			},
		},
	}
}

func arenaDiffSummary(cx *core.Scope, st *protocol.CheckoutStatus) string {
	switch {
	case st == nil || st.GitMissing || !st.IsGitRepo:
		return locales.CleanupKeepGitUnknown(cx)
	case st.Additions > 0 || st.Deletions > 0:
		return fmt.Sprintf("+%d -%d", st.Additions, st.Deletions)
	case st.Dirty:
		return locales.ShellUncommitted(cx)
	default:
		return locales.CleanupGitClean(cx)
	}
}

// ArenaLaneCard follows the workspace as its session works. The comparison view supplies a review action before adoption.
func ArenaLaneCard(cx *core.Scope, app *state.AppState, item func() protocol.Workspace, compact func() bool, review core.Node, adopt func()) core.Node {
	colors := ui.ColorsOf(cx)
	w := item()
	diffSummary := func() string { return arenaDiffSummary(cx, item().CheckoutStatus) }
	return core.View{
		TestID: "arena-lane-" + w.ID,
		Style:  core.Style{FlexGrow: 1, MinWidth: core.Pt(240), Gap: 8},
		StyleFunc: func() core.Style {
			if compact() {
				return core.Style{Width: core.Pct(100), Padding: core.Symmetric(10, 0), Borders: core.Edges{Top: 1}, BorderColors: core.EdgeColors{Top: colors.Line()}}
			}
			return core.Style{Padding: core.All(12), CornerRadius: 10, BorderWidth: 1, Background: colors.Surface(), BorderColor: colors.Line()}
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 6},
				Children: []core.Node{
					core.Text{
						ContentFunc: func() string { return item().Title },
						MaxLines:    1,
						Style:       core.Style{FontSize: 13, FontWeight: core.FontWeightSemibold, FlexShrink: core.Shrink(1)},
						StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
					},
					core.View{TestID: "arena-diff-" + w.ID, Children: []core.Node{motion.Badge{TextFunc: diffSummary}}},
				},
			},
			theme.Textf(func() string { return item().Branch }, 11.5, ui.Regular, colors.Muted),
			core.Show{When: func() bool { return item().ArenaCheck != nil }, Then: func(cx *core.Scope) core.Node { return arenaLaneCheck(cx, app, item) }},
			core.View{
				Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6, Margin: core.Edges{Top: 2}},
				Children: []core.Node{
					motion.Action{
						TestID:   "arena-open-" + w.ID,
						TextFunc: func() string { return locales.FleetOpenLane(cx) },
						Variant:  ui.ButtonSecondary,
						Size:     ui.SizeSmall,
						OnPress:  func() { app.SelectWorkspace(w.ID) },
					},
					review,
					motion.Action{
						TestID:   "arena-adopt-" + w.ID,
						TextFunc: func() string { return locales.FleetAdoptWinner(cx) },
						Icon:     lucide.Check,
						Variant:  ui.ButtonPrimary,
						Size:     ui.SizeSmall,
						OnPress:  adopt,
					},
				},
			},
		},
	}
}

// ArenaCheckBadge labels a lane's check once the session has started.
func ArenaCheckBadge(cx *core.Scope, check *protocol.ArenaCheck) (string, ui.BadgeVariant) {
	if check == nil {
		return "", ui.BadgeNeutral
	}
	switch check.Outcome() {
	case protocol.ArenaCheckTimedOut:
		return locales.ArenaCheckTimedOut(cx), ui.BadgeWarn
	case protocol.ArenaCheckNotStarted:
		return locales.ArenaCheckNotStarted(cx), ui.BadgeWarn
	case protocol.ArenaCheckRunning:
		return locales.ArenaCheckRunning(cx), ui.BadgeAccent
	case protocol.ArenaCheckPassed:
		return locales.ArenaCheckPassed(cx), ui.BadgeSuccess
	case protocol.ArenaCheckFailed:
		return locales.ArenaCheckFailed(cx), ui.BadgeDanger
	}
	return "", ui.BadgeNeutral
}

// arenaLaneCheck shows how the lane's check went, with the end of a failed one's output, and runs it again.
func arenaLaneCheck(cx *core.Scope, app *state.AppState, item func() protocol.Workspace) core.Node {
	colors := ui.ColorsOf(cx)
	id := item().ID
	failed := func() bool { c := item().ArenaCheck; return c != nil && c.Status == protocol.ArenaCheckFailed }
	settled := func() bool {
		c := item().ArenaCheck
		return c != nil && (c.Status == protocol.ArenaCheckPassed || c.Status == protocol.ArenaCheckFailed)
	}
	return core.View{
		TestID: "arena-check-" + id,
		Style:  core.Style{Gap: 6},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
				Children: []core.Node{
					core.Show{
						When: func() bool { text, _ := ArenaCheckBadge(cx, item().ArenaCheck); return text != "" },
						Then: func(cx *core.Scope) core.Node {
							return motion.Badge{
								TextFunc:    func() string { text, _ := ArenaCheckBadge(cx, item().ArenaCheck); return text },
								VariantFunc: func() ui.BadgeVariant { _, v := ArenaCheckBadge(cx, item().ArenaCheck); return v },
							}
						},
					},
					core.Text{
						ContentFunc: func() string {
							if c := item().ArenaCheck; c != nil {
								return c.Command
							}
							return ""
						},
						MaxLines:  1,
						Style:     core.Style{FontFamily: ui.Mono, FontSize: 11, FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)},
						StyleFunc: theme.Colored(colors.Muted),
					},
					core.Show{When: settled, Then: func(cx *core.Scope) core.Node {
						return motion.IconButton{TestID: "arena-check-again-" + id, Icon: lucide.RotateCw, Size: 24, LabelFunc: func() string { return locales.ArenaCheckAgain(cx) }, OnPress: func() { app.CheckArenaLane(id) }}
					}},
				},
			},
			core.Show{
				When: func() bool { return failed() && item().ArenaCheck.Output != "" },
				Then: func(cx *core.Scope) core.Node {
					return core.Text{
						ContentFunc: func() string {
							if c := item().ArenaCheck; c != nil {
								return workspace.LastLines(c.Output, 4)
							}
							return ""
						},
						Style:     core.Style{FontFamily: ui.Mono, FontSize: 11},
						StyleFunc: theme.Colored(colors.Muted),
					}
				},
			},
		},
	}
}

// fleetRemoteArenaLaneCard renders an arena lane running on a non-active computer.
func fleetRemoteArenaLaneCard(cx *core.Scope, app *state.AppState, item func() fleetWorkspace, compact func() bool) core.Node {
	colors := ui.ColorsOf(cx)
	fw := item()
	key := fw.Key()
	diffSummary := func() string { return arenaDiffSummary(cx, item().Workspace.CheckoutStatus) }
	return core.View{
		TestID: "arena-lane-" + key,
		Style:  core.Style{FlexGrow: 1, MinWidth: core.Pt(240), Gap: 8},
		StyleFunc: func() core.Style {
			if compact() {
				return core.Style{Width: core.Pct(100), Padding: core.Symmetric(10, 0), Borders: core.Edges{Top: 1}, BorderColors: core.EdgeColors{Top: colors.Line()}}
			}
			return core.Style{Padding: core.All(12), CornerRadius: 10, BorderWidth: 1, Background: colors.Surface(), BorderColor: colors.Line()}
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 6},
				Children: []core.Node{
					core.Text{
						ContentFunc: func() string { return item().Workspace.Title },
						MaxLines:    1,
						Style:       core.Style{FontSize: 13, FontWeight: core.FontWeightSemibold, FlexShrink: core.Shrink(1)},
						StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
					},
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
						Children: []core.Node{
							core.Show{
								When: func() bool { return item().HostName != "" },
								Then: func(cx *core.Scope) core.Node {
									return motion.Badge{TextFunc: func() string { return item().HostName }}
								},
							},
							core.View{TestID: "arena-diff-" + key, Children: []core.Node{motion.Badge{TextFunc: diffSummary}}},
						},
					},
				},
			},
			theme.Textf(func() string { return item().Workspace.Branch }, 11.5, ui.Regular, colors.Muted),
			core.View{
				Style: core.Style{Direction: core.Row, Gap: 6, Margin: core.Edges{Top: 2}},
				Children: []core.Node{
					motion.Action{
						TestID:   "arena-open-" + key,
						TextFunc: func() string { return locales.FleetOpenLane(cx) },
						Variant:  ui.ButtonSecondary,
						Size:     ui.SizeSmall,
						OnPress:  func() { openFleetWorkspace(app, item()) },
					},
				},
			},
		},
	}
}

func fleetActiveLanes(cx *core.Scope, app *state.AppState, listFn func() []fleetWorkspace, rowStatsFor func(*core.Scope, string) func() fleetWSStats, compact func() bool) core.Node {
	colors := ui.ColorsOf(cx)
	return core.Show{
		When: func() bool { return len(listFn()) == 0 },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				Style: core.Style{Padding: core.All(28), AlignItems: core.AlignCenter, Gap: 8},
				StyleFunc: func() core.Style {
					if compact() {
						return core.Style{}
					}
					return core.Style{CornerRadius: 12, BorderWidth: 1, Background: colors.Inset(), BorderColor: colors.Line()}
				},
				Children: []core.Node{
					theme.Textf(func() string { return locales.SidebarNoWorkspaces(cx) }, 14, ui.Medium, colors.Text),
					theme.Textf(func() string { return locales.SidebarNoWorkspacesDesc(cx) }, 12.5, ui.Regular, colors.Muted),
					core.View{
						Style: core.Style{Direction: core.Row, Gap: 8, Margin: core.Edges{Top: 4}},
						Children: []core.Node{
							motion.Action{
								TextFunc: func() string { return locales.WelcomeStartDemo(cx) },
								Variant:  ui.ButtonPrimary,
								Size:     ui.SizeSmall,
								OnPress:  func() { app.CreateDemoWorkspace() },
							},
							motion.Action{
								TextFunc: func() string { return locales.FleetLaunchArena(cx) },
								Icon:     lucide.GitFork,
								Variant:  ui.ButtonSecondary,
								Size:     ui.SizeSmall,
								OnPress:  func() { app.ArenaLauncherOpen.Set(true) },
							},
						},
					},
				},
			}
		},
		Else: func(cx *core.Scope) core.Node {
			return core.View{
				TestID: "fleet-lanes-list",
				StyleFunc: func() core.Style {
					if compact() {
						return core.Style{}
					}
					return core.Style{Gap: 8}
				},
				Children: []core.Node{
					core.EachFunc(listFn, func(fw fleetWorkspace) string { return fw.Key() }, equalFleetWorkspace,
						func(cx *core.Scope, item func() fleetWorkspace, _ func() int) core.Node {
							return fleetWorkspaceRow(cx, app, item, rowStatsFor, compact)
						}),
				},
			}
		},
	}
}

func fleetWorkspaceRow(cx *core.Scope, app *state.AppState, item func() fleetWorkspace, rowStatsFor func(*core.Scope, string) func() fleetWSStats, compact func() bool) core.Node {
	colors := ui.ColorsOf(cx)
	fw := item()
	wsKey := fw.Key()

	rowStats := rowStatsFor(cx, wsKey)
	boardStatus := core.NewMemo(cx, func() protocol.WorkspaceBoardStatus {
		return effectiveFleetBoardStatus(app, item(), rowStats())
	})

	sessionSummary := func() string {
		st := rowStats()
		if st.attention > 0 {
			return locales.FleetLaneApprovalSummary(cx, st.total, fmt.Sprint(st.attention))
		}
		if st.running > 0 {
			return locales.FleetLaneRunningSummary(cx, st.total, fmt.Sprint(st.running))
		}
		return locales.FleetLaneIdleSummary(cx, st.total)
	}

	return core.View{
		TestID: "fleet-lane-" + wsKey,
		Style: core.Style{
			Direction:      core.Row,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifySpaceBetween,
			Wrap:           core.Wrap,
			Gap:            12,
		},
		StyleFunc: func() core.Style {
			if compact() {
				return Pages.Use(cx).Line(cx, 12).Merge(core.Style{Direction: core.Column, AlignItems: core.AlignStretch, Wrap: core.NoWrap, Gap: 6})
			}
			return core.Style{Padding: core.Symmetric(12, 14), CornerRadius: 10, BorderWidth: 1, Background: colors.Inset(), BorderColor: colors.Line()}
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(200)},
				Children: []core.Node{
					core.View{
						Style: core.Style{Width: core.Pt(9), Height: core.Pt(9), CornerRadius: 999, FlexShrink: core.NoShrink},
						StyleFunc: func() core.Style {
							return core.Style{Background: boardStatusColor(cx, boardStatus.Get())}
						},
					},
					core.View{
						Style: core.Style{Gap: 2, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
						Children: []core.Node{
							core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Wrap: core.Wrap},
								Children: []core.Node{
									core.Text{
										TestID:      "fleet-title-" + wsKey,
										ContentFunc: func() string { return sidebar.TaskTitle(item().Workspace, rowStats().title) },
										MaxLines:    1,
										Style:       core.Style{FontSize: 13.5, FontWeight: core.FontWeightSemibold, MaxWidth: core.Pct(100), FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
										StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
									},
									core.Show{
										When: func() bool { return item().HostName != "" },
										Then: func(cx *core.Scope) core.Node {
											return motion.Badge{TextFunc: func() string { return item().HostName }}
										},
									},
									core.Show{
										When: func() bool { return item().Offline },
										Then: func(cx *core.Scope) core.Node {
											return motion.Badge{TextFunc: func() string { return locales.HomeHostOffline(cx) }}
										},
									},
									motion.Badge{TextFunc: func() string { return boardStatusLabel(cx, boardStatus.Get()) }},
									core.Show{
										When: func() bool {
											st := item().Workspace.CheckoutStatus
											return st != nil && (st.Additions > 0 || st.Deletions > 0)
										},
										Then: func(cx *core.Scope) core.Node {
											return motion.Badge{TextFunc: func() string {
												if st := item().Workspace.CheckoutStatus; st != nil {
													return fmt.Sprintf("+%d -%d", st.Additions, st.Deletions)
												}
												return ""
											}}
										},
									},
								},
							},
							core.Show{
								When: func() bool { return item().Workspace.Comment != "" },
								Then: func(cx *core.Scope) core.Node {
									return core.Text{
										TestID:      "fleet-comment-" + wsKey,
										ContentFunc: func() string { return item().Workspace.Comment },
										MaxLines:    2,
										Style:       core.Style{FontSize: 12},
										StyleFunc:   theme.Colored(colors.Muted),
									}
								},
							},
							core.Text{
								ContentFunc: func() string {
									// The branch names the lane; a workspace without one shows only its sessions, never its directory path.
									if b := item().Workspace.Branch; b != "" {
										return b + "  ·  " + sessionSummary()
									}
									return sessionSummary()
								},
								MaxLines:  1,
								Style:     core.Style{FontSize: 11.5},
								StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} },
							},
						},
					},
				},
			},
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
				StyleFunc: func() core.Style {
					if compact() {
						return core.Style{Direction: core.RowReverse, JustifyContent: core.JustifyEnd, Padding: core.Edges{Left: 19}}
					}
					return core.Style{}
				},
				Children: []core.Node{
					// The badge already names the lane's status, so only the moves to another status are offered.
					core.Show{
						When: func() bool { return !item().Offline && boardStatus.Get() != protocol.BoardInReview },
						Then: func(cx *core.Scope) core.Node {
							return motion.Action{
								TextFunc: func() string { return locales.BoardInReview(cx) },
								Variant:  ui.ButtonGhost,
								Size:     ui.SizeSmall,
								OnPress:  func() { app.SetHostWorkspaceBoardStatus(item().HostID, item().Workspace.ID, protocol.BoardInReview) },
							}
						},
					},
					core.Show{
						When: func() bool { return !item().Offline && boardStatus.Get() != protocol.BoardDone },
						Then: func(cx *core.Scope) core.Node {
							return motion.Action{
								TextFunc: func() string { return locales.BoardDone(cx) },
								Variant:  ui.ButtonGhost,
								Size:     ui.SizeSmall,
								OnPress:  func() { app.SetHostWorkspaceBoardStatus(item().HostID, item().Workspace.ID, protocol.BoardDone) },
							}
						},
					},
					motion.Action{
						TestID:   "fleet-open-" + wsKey,
						TextFunc: func() string { return locales.FleetOpenLane(cx) },
						Variant:  ui.ButtonSecondary,
						Size:     ui.SizeSmall,
						OnPress:  func() { openFleetWorkspace(app, item()) },
					},
				},
			},
		},
	}
}
