package spaces

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone/navigation"
	"github.com/yldm-ai/kaji/apps/internal/ui/sidebar"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// spaceStatus filters the Workspaces list by live attention state.
type spaceStatus string

const (
	spaceStatusAll     spaceStatus = ""
	spaceStatusWaiting spaceStatus = "waiting"
	spaceStatusBlocked spaceStatus = "blocked"
	spaceStatusRunning spaceStatus = "running"
	spaceStatusFailed  spaceStatus = "failed"
	spaceStatusUnread  spaceStatus = "unread"

	recentTasksMax = 4
)

// stuck reports whether a workspace of kind shows as blocked when one of its sessions is. What else waits, failed or is at work in it goes first, as in its row's badge.
func stuck(kind state.AttentionKind, blocked bool) bool {
	return blocked && (kind == state.AttentionReady || kind == state.AttentionIdle)
}

// hostStatus is statusOfKind for a workspace of another host (tracked).
func hostStatus(app *state.AppState, hw state.HostWorkspace) spaceStatus {
	kind, away := app.HostWorkspaceAttention(hw)
	return answerable(statusOfKind(kind, app.HostWorkspaceBlocked(hw), false, false), away)
}

// answerable is st for a workspace of a host that is away or not. What waits on one that is away can be given no answer, so it counts as blocked, as in the control center.
func answerable(st spaceStatus, away bool) spaceStatus {
	if away && st == spaceStatusWaiting {
		return spaceStatusBlocked
	}
	return st
}

// statusOfKind is the filter for kind. A turn that a usage limit stopped goes on by itself and counts as running, as in the Control tab.
func statusOfKind(kind state.AttentionKind, blocked, archived, completed bool) spaceStatus {
	if archived || completed {
		return spaceStatusAll
	}
	if stuck(kind, blocked) {
		return spaceStatusBlocked
	}
	switch kind {
	case state.AttentionPermission, state.AttentionQuestion:
		return spaceStatusWaiting
	case state.AttentionFailed:
		return spaceStatusFailed
	case state.AttentionWorking, state.AttentionUsageLimited:
		return spaceStatusRunning
	case state.AttentionReady:
		return spaceStatusUnread
	default:
		return spaceStatusAll
	}
}

func badgeOfKind(kind state.AttentionKind, archived, completed bool) phone.Badge {
	if archived || completed {
		return phone.NoBadge
	}
	switch kind {
	case state.AttentionPermission:
		return phone.Approve
	case state.AttentionQuestion:
		return phone.Question
	case state.AttentionFailed:
		return phone.Failed
	case state.AttentionWorking, state.AttentionUsageLimited:
		return phone.Working
	default:
		return phone.NoBadge
	}
}

func statusRank(kind state.AttentionKind, blocked bool) int {
	if stuck(kind, blocked) {
		return 2
	}
	switch kind {
	case state.AttentionPermission:
		return 0
	case state.AttentionQuestion:
		return 1
	case state.AttentionFailed:
		return 3
	case state.AttentionUsageLimited:
		return 4
	case state.AttentionWorking:
		return 5
	case state.AttentionReady:
		return 6
	case state.AttentionSnoozed:
		return 7
	default:
		return 8
	}
}

func compareHostKey(h1, w1, h2, w2 string) int {
	n1, n2 := len(h1)+1+len(w1), len(h2)+1+len(w2)
	n := min(n1, n2)
	byteAt := func(h, w string, i int) byte {
		if i < len(h) {
			return h[i]
		}
		if i == len(h) {
			return '-'
		}
		return w[i-len(h)-1]
	}
	for i := 0; i < n; i++ {
		b1, b2 := byteAt(h1, w1, i), byteAt(h2, w2, i)
		if b1 != b2 {
			if b1 < b2 {
				return -1
			}
			return 1
		}
	}
	return cmp.Compare(n1, n2)
}

func compareFoldName(a, b string) int {
	n := min(len(a), len(b))
	for i := 0; i < n; i++ {
		ca, cb := a[i], b[i]
		if ca >= utf8.RuneSelf || cb >= utf8.RuneSelf {
			return cmp.Compare(strings.ToLower(a), strings.ToLower(b))
		}
		if ca >= 'A' && ca <= 'Z' {
			ca += 'a' - 'A'
		}
		if cb >= 'A' && cb <= 'Z' {
			cb += 'a' - 'A'
		}
		if ca != cb {
			if ca < cb {
				return -1
			}
			return 1
		}
	}
	if len(a) != len(b) {
		for i := n; i < len(a); i++ {
			if a[i] >= utf8.RuneSelf {
				return cmp.Compare(strings.ToLower(a), strings.ToLower(b))
			}
		}
		for i := n; i < len(b); i++ {
			if b[i] >= utf8.RuneSelf {
				return cmp.Compare(strings.ToLower(a), strings.ToLower(b))
			}
		}
		if len(a) < len(b) {
			return -1
		}
		return 1
	}
	return 0
}

type remoteWSSessionInfo struct {
	title     string
	provider  string
	updatedAt time.Time
	bestRank  int
	bestAt    time.Time
	hasBest   bool
}

func buildRemoteWSSessions(sessions []protocol.SessionSnapshot) map[string]remoteWSSessionInfo {
	if len(sessions) == 0 {
		return nil
	}
	out := make(map[string]remoteWSSessionInfo, min(len(sessions), 64))
	for i := range sessions {
		s := &sessions[i]
		if s.Archived {
			continue
		}
		info := out[s.WorkspaceID]
		if s.UpdatedAt.After(info.updatedAt) {
			info.updatedAt = s.UpdatedAt
		}
		rank := 5
		switch {
		case len(s.PendingPermissions) > 0 || len(s.PendingQuestions) > 0:
			rank = 0
		case s.AttentionRequired && s.AttentionReason == protocol.AttentionError:
			rank = 1
		case s.Status == protocol.SessionStatusRunning || s.Status == protocol.SessionStatusInitializing:
			rank = 2
		case s.AttentionRequired:
			rank = 3
		case s.Status == protocol.SessionStatusIdle:
			rank = 4
		}
		if !info.hasBest || rank < info.bestRank || (rank == info.bestRank && s.UpdatedAt.After(info.bestAt)) {
			info.hasBest = true
			info.bestRank = rank
			info.bestAt = s.UpdatedAt
			info.title = s.Title
			info.provider = s.Provider
		}
		out[s.WorkspaceID] = info
	}
	return out
}

func projectOverviewRank(c glanceCounts) int {
	switch {
	case c.waiting > 0:
		return 0
	case c.blocked > 0:
		return 1
	case c.failed > 0:
		return 2
	case c.running > 0:
		return 3
	case c.unread > 0:
		return 4
	case c.total > 0:
		return 5
	default:
		return 6
	}
}

func hostWorkspaceSession(app *state.AppState, hw state.HostWorkspace) (title, provider string, updatedAt time.Time) {
	updatedAt = hw.Workspace.UpdatedAt
	remote, ok := app.RemoteSessions.Get()[hw.HostID]
	if !ok {
		return "", "", updatedAt
	}
	var best *protocol.SessionSnapshot
	bestRank := 99
	for i := range remote.Sessions {
		s := &remote.Sessions[i]
		if s.WorkspaceID != hw.Workspace.ID || s.Archived {
			continue
		}
		if s.UpdatedAt.After(updatedAt) {
			updatedAt = s.UpdatedAt
		}
		rank := 5
		switch {
		case len(s.PendingPermissions) > 0 || len(s.PendingQuestions) > 0:
			rank = 0
		case s.AttentionRequired && s.AttentionReason == protocol.AttentionError:
			rank = 1
		case s.Status == protocol.SessionStatusRunning || s.Status == protocol.SessionStatusInitializing:
			rank = 2
		case s.AttentionRequired:
			rank = 3
		case s.Status == protocol.SessionStatusIdle:
			rank = 4
		}
		if best == nil || rank < bestRank || (rank == bestRank && s.UpdatedAt.After(best.UpdatedAt)) {
			best, bestRank = s, rank
		}
	}
	if best != nil {
		return best.Title, best.Provider, updatedAt
	}
	return "", "", updatedAt
}

type glanceCounts struct {
	total   int
	waiting int
	blocked int
	running int
	failed  int
	unread  int
}

func (c glanceCounts) hasActive() bool {
	return c.waiting > 0 || c.blocked > 0 || c.running > 0 || c.failed > 0 || c.unread > 0
}

func (c *glanceCounts) add(st spaceStatus) {
	c.total++
	switch st {
	case spaceStatusWaiting:
		c.waiting++
	case spaceStatusBlocked:
		c.blocked++
	case spaceStatusRunning:
		c.running++
	case spaceStatusFailed:
		c.failed++
	case spaceStatusUnread:
		c.unread++
	}
}

func summarizeCounts(cx *core.Scope, c glanceCounts) string {
	var parts []string
	if c.waiting > 0 {
		parts = append(parts, locales.PhSpaceWaitingCount(cx, strconv.Itoa(c.waiting)))
	}
	if c.blocked > 0 {
		parts = append(parts, locales.PhSpaceBlockedCount(cx, strconv.Itoa(c.blocked)))
	}
	if c.failed > 0 && len(parts) < 2 {
		parts = append(parts, locales.PhSpaceFailedCount(cx, strconv.Itoa(c.failed)))
	}
	if c.running > 0 && len(parts) < 2 {
		parts = append(parts, locales.PhSpaceRunningCount(cx, strconv.Itoa(c.running)))
	}
	if c.unread > 0 && len(parts) < 2 {
		parts = append(parts, locales.PhSpaceUnreadCount(cx, strconv.Itoa(c.unread)))
	}
	if len(parts) > 0 {
		return strings.Join(parts, " · ")
	}
	if c.total == 0 {
		return locales.PhSpaceNoTasks(cx)
	}
	return locales.PhSpaceTaskCount(cx, c.total)
}

func countsStatusBadge(c glanceCounts) phone.Badge {
	switch {
	case c.waiting > 0:
		return phone.Approve
	case c.failed > 0:
		return phone.Failed
	case c.running > 0:
		return phone.Working
	default:
		return phone.NoBadge
	}
}

func countsTone(colors phone.Colors, c glanceCounts) core.Color {
	switch {
	case c.waiting > 0, c.blocked > 0:
		return colors.Waiting()
	case c.failed > 0:
		return colors.Danger()
	case c.running > 0:
		return colors.Up()
	case c.unread > 0:
		return colors.Unread()
	default:
		return colors.Muted()
	}
}

// phoneStatusGlance shows live counts of what the list holds at the top of Workspaces and filters the list in one tap.
func phoneStatusGlance(cx *core.Scope, app *state.AppState, counts func() glanceCounts, statusFilter *core.Signal[spaceStatus]) core.Node {
	colors := phone.ColorsOf(cx)
	shown := func() bool {
		return !app.ShowArchived.Get() && (counts().hasActive() || statusFilter.Get() != spaceStatusAll)
	}
	pill := func(id string, status spaceStatus, label func() string, count func() int, dot func() core.Color, tone func() core.Color) core.Node {
		visible := func() bool {
			return status == spaceStatusAll || count() > 0 || statusFilter.Get() == status
		}
		on := func() bool { return statusFilter.Get() == status }
		num := func() string { return strconv.Itoa(count()) }
		toggle := func() {
			cx.PlayHaptic(core.HapticSelection)
			if status == spaceStatusAll || core.Untracked(cx, on) {
				statusFilter.Set(spaceStatusAll)
				return
			}
			statusFilter.Set(status)
		}
		return core.Show{When: visible, Then: func(cx *core.Scope) core.Node {
			var kids []core.Node
			if dot != nil {
				kids = append(kids, core.View{Style: core.Style{Width: core.Pt(8), Height: core.Pt(8), CornerRadius: 4, FlexShrink: core.NoShrink}, StyleFunc: theme.Filled(dot)})
			}
			name := phone.Label(label, phone.TypeMeta, nil, 1)
			name.StyleFunc = func() core.Style {
				if on() {
					return core.Style{Color: colors.Text(), FontWeight: ui.Semibold}
				}
				return core.Style{Color: colors.Muted(), FontWeight: ui.Medium}
			}
			number := phone.Label(num, phone.TypeMeta.Merge(core.Style{FontVariant: core.FontTabularNums}), nil, 1)
			number.StyleFunc = func() core.Style {
				if tone != nil && count() > 0 {
					return core.Style{Color: tone(), FontWeight: ui.Bold}
				}
				if on() {
					return core.Style{Color: colors.Text(), FontWeight: ui.Semibold}
				}
				return core.Style{Color: colors.Faint(), FontWeight: ui.Medium}
			}
			kids = append(kids, name, number)
			return base.Button{
				Role:      core.RoleTab,
				TestID:    "spaces-glance-" + id,
				Selected:  on,
				LabelFunc: func() string { return label() + ", " + num() },
				OnPress:   func(core.PressEvent) { toggle() },
				Style:     core.Style{Height: core.Pt(phone.Target), MinWidth: core.Pt(phone.Target), JustifyContent: core.JustifyCenter},
				StyleFunc: phone.Pressed(cx),
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 6, Height: core.Pt(32), CornerRadius: 16, Padding: core.Symmetric(0, 11), BorderWidth: 1},
						StyleFunc: func() core.Style {
							if on() {
								return core.Style{Background: colors.ChipFill(), BorderColor: colors.ChipFill()}
							}
							return core.Style{Background: colors.Surface(), BorderColor: colors.Line()}
						},
						Children: kids,
					},
				},
			}
		}}
	}
	return core.Show{When: shown, Then: func(cx *core.Scope) core.Node {
		return core.View{Style: core.Style{Width: core.Pct(100), MaxWidth: core.Pt(phone.MaxWidth), AlignSelf: core.AlignCenter, FlexShrink: core.NoShrink}, Children: []core.Node{
			core.Scroll{Behavior: phone.Typing, TestID: "spaces-glance", Horizontal: true, HideIndicator: true, Style: core.Style{Height: core.Pt(phone.Target), FlexShrink: core.NoShrink}, Children: []core.Node{
				core.View{Role: core.RoleTabList, Style: core.Style{Direction: core.Row, Gap: 6, Padding: core.Symmetric(0, phone.Inset)}, Children: []core.Node{
					pill("all", spaceStatusAll, func() string { return locales.PhSpaceAll(cx) }, func() int { return counts().total }, nil, nil),
					pill("waiting", spaceStatusWaiting, func() string { return locales.PhControlWaiting(cx) }, func() int { return counts().waiting }, colors.WaitingFill, colors.Waiting),
					pill("blocked", spaceStatusBlocked, func() string { return locales.TaskBoardBlocked(cx) }, func() int { return counts().blocked }, colors.WaitingFill, colors.Waiting),
					pill("running", spaceStatusRunning, func() string { return locales.PhControlRunning(cx) }, func() int { return counts().running }, colors.Up, colors.Up),
					pill("failed", spaceStatusFailed, func() string { return locales.PhControlFailed(cx) }, func() int { return counts().failed }, colors.Danger, colors.Danger),
					pill("unread", spaceStatusUnread, func() string { return locales.PhSpaceUnread(cx) }, func() int { return counts().unread }, colors.Unread, colors.Unread),
				}},
			}},
		}}
	}}
}

type projectOverview struct {
	id       string
	name     string
	counts   glanceCounts
	latestAt time.Time
}

func equalProjectOverviews(a, b []projectOverview) bool {
	return slices.Equal(a, b)
}

// phoneProjectsOverview renders concrete project cards so users can see every project's live status, filter to it in one tap, or start a new task immediately.
func phoneProjectsOverview(cx *core.Scope, app *state.AppState, idx *sidebar.SidebarIndex, projectFilter *core.Signal[string], filtering, choosing func() bool) core.Node {
	colors := phone.ColorsOf(cx)
	sh := app.Shell
	projects := core.NewMemoFunc(cx, func() []projectOverview {
		if app.ShowArchived.Get() {
			return nil
		}
		list := app.Projects.Get()
		byID := make(map[string]int, len(list))
		out := make([]projectOverview, 0, len(list))
		for i := range list {
			p := &list[i]
			if p.ID == "" {
				continue
			}
			byID[p.ID] = len(out)
			out = append(out, projectOverview{id: p.ID, name: cmp.Or(p.Name, p.ID)})
		}
		workspaces := app.Workspaces.Get()
		completed, away := sh.CompletedSet(), app.ActiveHostAway()
		idx.TrackSummaries()
		now := time.Now()
		// A card counts what the list shows of its project, since a tap on it opens just that.
		hidden := sh.HiddenWorkspaces()
		for i := range workspaces {
			w := &workspaces[i]
			if w.Archived || w.ProjectID == "" || hidden(*w) {
				continue
			}
			slot, ok := byID[w.ProjectID]
			if !ok {
				slot = len(out)
				byID[w.ProjectID] = slot
				out = append(out, projectOverview{id: w.ProjectID, name: w.ProjectID})
			}
			sum := idx.SummaryUntracked(w.ID)
			kind := sidebar.KindFromSummaryPtr(w, sum, now)
			out[slot].counts.add(answerable(statusOfKind(kind, sum.Blocked, false, completed[w.ID]), away))
			at := w.UpdatedAt
			if sAt := sum.LatestAt(); sAt.After(at) {
				at = sAt
			}
			if at.After(out[slot].latestAt) {
				out[slot].latestAt = at
			}
		}
		slices.SortFunc(out, func(a, b projectOverview) int {
			if d := cmp.Compare(projectOverviewRank(a.counts), projectOverviewRank(b.counts)); d != 0 {
				return d
			}
			if !a.latestAt.Equal(b.latestAt) {
				if a.latestAt.After(b.latestAt) {
					return -1
				}
				return 1
			}
			return compareFoldName(a.name, b.name)
		})
		return out
	}, equalProjectOverviews).Get

	shown := func() bool {
		if app.ShowArchived.Get() || filtering() || choosing() || sh.GroupingNow() != state.SidebarGroupProject || app.SelectedLabelID.Get() != "" {
			return false
		}
		ps := projects()
		if len(ps) == 0 {
			return false
		}
		if len(ps) > 1 {
			return true
		}
		return ps[0].counts.total == 0
	}

	return core.Show{When: shown, Then: func(cx *core.Scope) core.Node {
		return core.View{TestID: "spaces-projects", Style: core.Style{Margin: core.Edges{Bottom: 4}}, Children: []core.Node{
			phone.SectionHeader(cx, func() string { return locales.NavProjects(cx) }, func() string { return strconv.Itoa(len(projects())) }),
			core.Scroll{
				Behavior:      phone.Typing,
				Horizontal:    true,
				HideIndicator: true,
				Style:         core.Style{FlexShrink: core.NoShrink},
				Children: []core.Node{
					core.View{Style: core.Style{Direction: core.Row, Gap: 10, Padding: core.Symmetric(2, phone.Inset)}, Children: []core.Node{
						core.Each(projects, func(p projectOverview) string { return p.id }, func(cx *core.Scope, item func() projectOverview, _ func() int) core.Node {
							id := item().id
							selected := func() bool { return projectFilter.Get() == id }
							summary := func() string { return summarizeCounts(cx, item().counts) }
							badge := func() phone.Badge { return countsStatusBadge(item().counts) }
							tile := core.View{
								Style: core.Style{Width: core.Pt(28), Height: core.Pt(28), FlexShrink: core.NoShrink},
								Children: []core.Node{
									core.View{
										Style: core.Style{Width: core.Pt(28), Height: core.Pt(28), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}.Merge(phone.Rounded(8)),
										StyleFunc: func() core.Style {
											return core.Style{Background: theme.IdentityFill(theme.DeriveIdentityName(id))}
										},
										Children: []core.Node{
											func() core.Node {
												l := phone.Label(func() string { return phone.Initial(item().name) }, core.Style{FontSize: 13, LineHeight: 16, FontWeight: ui.Bold}, func() core.Color { return core.RGB(0xFFFFFF) }, 1)
												l.MaxFontSizeMultiplier = 1.2
												return l
											}(),
										},
									},
									core.Show{When: func() bool { b := badge(); return b != phone.NoBadge && b != phone.Done }, Then: func(cx *core.Scope) core.Node {
										return core.View{
											Style:     core.Style{Position: core.Absolute, Right: core.Pt(-3), Bottom: core.Pt(-3), Padding: core.All(2), CornerRadius: 7},
											StyleFunc: theme.Filled(colors.Surface),
											Children: []core.Node{
												core.View{Style: core.Style{Width: core.Pt(9), Height: core.Pt(9), CornerRadius: 4.5}, StyleFunc: func() core.Style {
													switch badge() {
													case phone.Approve, phone.Question:
														return core.Style{Background: colors.WaitingFill()}
													case phone.Failed:
														return core.Style{Background: colors.Danger()}
													default:
														return core.Style{Background: colors.Up()}
													}
												}},
											},
										}
									}},
								},
							}
							return core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Width: core.Pt(196), MinHeight: core.Pt(72), BorderWidth: 1.5, Padding: core.Edges{Right: 4}}.Merge(phone.Rounded(phone.RadiusCard)),
								StyleFunc: func() core.Style {
									s := core.Style{Background: colors.Surface(), BorderColor: colors.Line()}
									if selected() {
										s.BorderColor = colors.AccentFill()
									}
									return s
								},
								Children: []core.Node{
									base.Button{
										TestID:   "spaces-project-card-" + id,
										Selected: selected,
										LabelFunc: func() string {
											return phone.Spoken(item().name, summary())
										},
										OnPress: func(core.PressEvent) {
											if item().counts.total == 0 {
												navigation.Of(sh).OpenCompose(navigation.ComposeTarget{Project: id})
												return
											}
											cx.PlayHaptic(core.HapticSelection)
											if core.Untracked(cx, selected) {
												projectFilter.Set("")
											} else {
												projectFilter.Set(id)
											}
										},
										Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0), MinHeight: core.Pt(70), JustifyContent: core.JustifyCenter, Gap: 6, Padding: core.Edges{Top: 10, Left: 12, Bottom: 10, Right: 2}},
										StyleFunc: func() core.Style {
											return core.Style{Active: &core.Style{Opacity: core.Alpha(.7)}, FocusVisible: ui.FocusRing(-2)}
										},
										Children: []core.Node{
											core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8}, Children: []core.Node{
												tile,
												phone.Label(func() string { return item().name }, phone.TypeBody.Merge(core.Style{FontWeight: ui.Semibold, FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}), colors.Text, 1),
											}},
											phone.Label(summary, phone.TypeMeta.Merge(core.Style{FontWeight: ui.Medium}), func() core.Color { return countsTone(colors, item().counts) }, 1),
										},
									},
									phone.IconButton{
										TestID:  "spaces-project-new-" + id,
										Icon:    lucide.Plus,
										Size:    18,
										Tint:    colors.Muted,
										Label:   func() string { return locales.PhWorkNewSession(cx) + ", " + item().name },
										OnPress: func() { navigation.Of(sh).OpenCompose(navigation.ComposeTarget{Project: id}) },
									},
								},
							}
						}),
					}},
				},
			},
		}}
	}}
}

// phoneProjectFilter names the selected project filter above the list and clears it in one tap.
func phoneProjectFilter(cx *core.Scope, app *state.AppState, projectFilter *core.Signal[string]) core.Node {
	return core.Show{When: func() bool { return projectFilter.Get() != "" }, Then: func(cx *core.Scope) core.Node {
		colors := phone.ColorsOf(cx)
		id := projectFilter.Get
		name := func() string { return cmp.Or(phone.ProjectName(app, id()), id()) }
		return core.View{TestID: "spaces-project-filter", Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, MinHeight: core.Pt(phone.Target), Padding: core.Edges{Left: phone.Inset, Right: 4}, FlexShrink: core.NoShrink, Width: core.Pct(100), MaxWidth: core.Pt(phone.MaxWidth), AlignSelf: core.AlignCenter}, Children: []core.Node{
			phone.Swatch(func() core.Color { return theme.IdentityFill(theme.DeriveIdentityName(id())) }),
			phone.Label(name, phone.TypeButton.Merge(core.Style{FontWeight: ui.Medium, FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}), colors.Text, 1),
			phone.IconButton{TestID: "spaces-project-filter-clear", Icon: lucide.X, Size: 20, Label: func() string { return locales.PhSpaceClearProject(cx) }, OnPress: func() { projectFilter.Set("") }},
		}}
	}}
}

type recentTaskItem struct {
	key         string
	remote      bool
	ws          protocol.Workspace
	hw          state.HostWorkspace
	title       string
	contextName string
	provider    string
	hostColor   string
	kind        state.AttentionKind
	workingText string
	blocked     bool
	unread      bool
	offline     bool
	updatedAt   time.Time
	add, del    int
}

func equalRecentTasks(a, b []recentTaskItem) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		x, y := a[i], b[i]
		if x.key != y.key || x.remote != y.remote || x.title != y.title || x.contextName != y.contextName ||
			x.provider != y.provider || x.hostColor != y.hostColor || x.kind != y.kind ||
			x.workingText != y.workingText || x.blocked != y.blocked || x.unread != y.unread || x.offline != y.offline ||
			!x.updatedAt.Equal(y.updatedAt) || x.add != y.add || x.del != y.del {
			return false
		}
	}
	return true
}

// phoneRecentTasks surfaces the top urgent and recent concrete tasks across projects and computers for one-tap open.
func phoneRecentTasks(
	cx *core.Scope,
	app *state.AppState,
	idx *sidebar.SidebarIndex,
	sections func() []state.SidebarSection,
	hosts func() []state.HostGroup,
	projectFilter *core.Signal[string],
	statusFilter *core.Signal[spaceStatus],
	filtering, choosing func() bool,
	leave func(),
) core.Node {
	colors := phone.ColorsOf(cx)
	sh := app.Shell
	now := idx.Now

	tasks := core.NewMemoFunc(cx, func() []recentTaskItem {
		if app.ShowArchived.Get() || filtering() || choosing() ||
			projectFilter.Get() != "" || statusFilter.Get() != spaceStatusAll ||
			app.SelectedLabelID.Get() != "" || sh.GroupingNow() != state.SidebarGroupProject {
			return nil
		}
		secs := sections()
		hs := hosts()
		hasRemote := false
		for hi := range hs {
			if len(hs[hi].Workspaces) > 0 {
				hasRemote = true
				break
			}
		}

		type recentCand struct {
			remote    bool
			rank      int
			updatedAt time.Time
			secOrHost int
			wsIdx     int
			kind      state.AttentionKind
			blocked   bool
			completed bool
			offline   bool
			sum       sidebar.WsSessionSummary
			remTitle  string
			remProv   string
		}
		candKeyLess := func(a, b *recentCand) bool {
			if a.remote != b.remote {
				return a.remote
			}
			if !a.remote {
				wa := &secs[a.secOrHost].Workspaces[a.wsIdx]
				wb := &secs[b.secOrHost].Workspaces[b.wsIdx]
				return wa.ID < wb.ID
			}
			ha := &hs[a.secOrHost].Workspaces[a.wsIdx]
			hb := &hs[b.secOrHost].Workspaces[b.wsIdx]
			return compareHostKey(ha.HostID, ha.Workspace.ID, hb.HostID, hb.Workspace.ID) < 0
		}
		candBetter := func(a, b *recentCand) bool {
			if a.rank != b.rank {
				return a.rank < b.rank
			}
			if !a.updatedAt.Equal(b.updatedAt) {
				return a.updatedAt.After(b.updatedAt)
			}
			return candKeyLess(a, b)
		}

		var top [recentTasksMax]recentCand
		nTop := 0
		insertTop := func(c recentCand) {
			if nTop == recentTasksMax && !candBetter(&c, &top[recentTasksMax-1]) {
				return
			}
			pos := nTop
			if pos == recentTasksMax {
				pos = recentTasksMax - 1
			} else {
				nTop++
			}
			for pos > 0 && candBetter(&c, &top[pos-1]) {
				top[pos] = top[pos-1]
				pos--
			}
			top[pos] = c
		}

		completedSet := sh.CompletedSet()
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
		firstProj := ""
		hasProj := false
		multiProj := false
		for si := range secs {
			wsList := secs[si].Workspaces
			for wi := range wsList {
				w := &wsList[wi]
				if w.Archived {
					continue
				}
				if seen != nil {
					if _, dup := seen[w.ID]; dup {
						continue
					}
					seen[w.ID] = struct{}{}
				}
				if !hasProj {
					firstProj = w.ProjectID
					hasProj = true
				} else if !multiProj && w.ProjectID != firstProj {
					multiProj = true
				}
				sum := idx.SummaryUntracked(w.ID)
				kind := sidebar.KindFromSummaryPtr(w, sum, nowT)
				completed := completedSet[w.ID]
				if completed {
					kind = state.AttentionIdle
				}
				at := w.UpdatedAt
				if sAt := sum.LatestAt(); sAt.After(at) {
					at = sAt
				}
				insertTop(recentCand{
					remote:    false,
					rank:      statusRank(kind, sum.Blocked && !completed),
					updatedAt: at,
					secOrHost: si,
					wsIdx:     wi,
					kind:      kind,
					blocked:   stuck(kind, sum.Blocked && !completed),
					completed: completed,
					sum:       sum,
				})
			}
		}

		if hasRemote {
			remotes := app.RemoteSessions.Get()
			for hi := range hs {
				h := &hs[hi]
				if len(h.Workspaces) == 0 {
					continue
				}
				var byHost map[string]map[string]remoteWSSessionInfo
				for wi := range h.Workspaces {
					hw := &h.Workspaces[wi]
					kind, offline := app.HostWorkspaceAttention(*hw)
					blocked := app.HostWorkspaceBlocked(*hw)
					at := hw.Workspace.UpdatedAt
					sessTitle, provider := "", ""
					if byHost == nil {
						byHost = make(map[string]map[string]remoteWSSessionInfo, 1)
					}
					wsMap, built := byHost[hw.HostID]
					if !built {
						if rem, ok := remotes[hw.HostID]; ok {
							wsMap = buildRemoteWSSessions(rem.Sessions)
						}
						byHost[hw.HostID] = wsMap
					}
					if info, ok := wsMap[hw.Workspace.ID]; ok {
						if info.updatedAt.After(at) {
							at = info.updatedAt
						}
						if info.hasBest {
							sessTitle, provider = info.title, info.provider
						}
					}
					insertTop(recentCand{
						remote:    true,
						rank:      statusRank(kind, blocked),
						updatedAt: at,
						secOrHost: hi,
						wsIdx:     wi,
						kind:      kind,
						blocked:   stuck(kind, blocked),
						offline:   offline || h.Offline,
						remTitle:  sessTitle,
						remProv:   provider,
					})
				}
			}
		}

		if nTop == 0 || (!multiProj && !hasRemote) {
			return nil
		}

		items := make([]recentTaskItem, nTop)
		for i := range nTop {
			c := &top[i]
			if !c.remote {
				w := secs[c.secOrHost].Workspaces[c.wsIdx]
				var add, del int
				if w.CheckoutStatus != nil {
					add, del = w.CheckoutStatus.Additions, w.CheckoutStatus.Deletions
				}
				workingText := ""
				if c.kind == state.AttentionWorking && !c.completed {
					workingText = sidebar.WorkingLabelFromSummary(cx, c.sum)
				}
				items[i] = recentTaskItem{
					key:         "local-" + w.ID,
					ws:          w,
					title:       cmp.Or(state.WorkTitle(w, c.sum.RowSessionTitle), w.Branch, w.ID),
					contextName: cmp.Or(phone.ProjectName(app, w.ProjectID), w.ProjectID),
					provider:    c.sum.RowSessionProvider,
					kind:        c.kind,
					workingText: workingText,
					blocked:     c.blocked,
					unread:      c.kind == state.AttentionReady && !c.completed && !c.blocked,
					updatedAt:   c.updatedAt,
					add:         add,
					del:         del,
				}
			} else {
				h := &hs[c.secOrHost]
				hw := h.Workspaces[c.wsIdx]
				var add, del int
				if hw.Workspace.CheckoutStatus != nil {
					add, del = hw.Workspace.CheckoutStatus.Additions, hw.Workspace.CheckoutStatus.Deletions
				}
				items[i] = recentTaskItem{
					key:         "host-" + hw.HostID + "-" + hw.Workspace.ID,
					remote:      true,
					hw:          hw,
					title:       cmp.Or(state.WorkTitle(hw.Workspace, c.remTitle), hw.Workspace.Branch, hw.Workspace.ID),
					contextName: hw.HostName,
					provider:    c.remProv,
					hostColor:   h.Color,
					kind:        c.kind,
					blocked:     c.blocked,
					unread:      c.kind == state.AttentionReady && !c.blocked,
					offline:     c.offline,
					updatedAt:   c.updatedAt,
					add:         add,
					del:         del,
				}
			}
		}
		return items
	}, equalRecentTasks).Get

	return core.Show{When: func() bool { return len(tasks()) > 0 }, Then: func(cx *core.Scope) core.Node {
		return core.View{TestID: "spaces-recent", Style: core.Style{Margin: core.Edges{Bottom: 6}}, Children: []core.Node{
			phone.SectionHeader(cx, func() string { return locales.PhSpaceRecentTasks(cx) }, func() string { return strconv.Itoa(len(tasks())) }),
			core.View{
				Style:     core.Style{Margin: core.Symmetric(0, phone.Inset), Overflow: core.Hidden}.Merge(phone.Rounded(phone.RadiusCard)),
				StyleFunc: theme.Filled(colors.Surface),
				Children: []core.Node{
					core.Each(tasks, func(it recentTaskItem) string { return it.key }, func(cx *core.Scope, item func() recentTaskItem, _ func() int) core.Node {
						key := item().key
						badge := func() phone.Badge { return badgeOfKind(item().kind, false, false) }
						var lead core.Node
						if item().remote {
							lead = core.View{
								Style: core.Style{Width: core.Pt(36), Height: core.Pt(36), FlexShrink: core.NoShrink},
								Children: []core.Node{
									core.View{
										Style: core.Style{Width: core.Pt(36), Height: core.Pt(36), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}.Merge(phone.Rounded(10)),
										StyleFunc: func() core.Style {
											c := item().hostColor
											if c == "" {
												c = theme.DeriveIdentityName(item().contextName)
											}
											return core.Style{Background: theme.IdentityFill(c)}
										},
										Children: []core.Node{theme.Icon(lucide.Server, 18, func() core.Color { return core.RGB(0xFFFFFF) })},
									},
									core.Show{When: func() bool { b := badge(); return b != phone.NoBadge && b != phone.Done }, Then: func(cx *core.Scope) core.Node {
										return core.View{
											Style:     core.Style{Position: core.Absolute, Right: core.Pt(-3), Bottom: core.Pt(-3), Padding: core.All(2), CornerRadius: 8},
											StyleFunc: theme.Filled(colors.Surface),
											Children: []core.Node{
												core.View{Style: core.Style{Width: core.Pt(10), Height: core.Pt(10), CornerRadius: 5}, StyleFunc: func() core.Style {
													switch badge() {
													case phone.Approve, phone.Question:
														return core.Style{Background: colors.WaitingFill()}
													case phone.Failed:
														return core.Style{Background: colors.Danger()}
													default:
														return core.Style{Background: colors.Up()}
													}
												}},
											},
										}
									}},
								},
							}
						} else {
							lead = phone.TileAvatar{
								Project:  func() string { return item().ws.ProjectID },
								Provider: func() string { return item().provider },
								Size:     36,
								Badge:    badge,
								Behind:   colors.Surface,
							}
						}
						statusWord := func() string {
							it := item()
							if it.blocked {
								return locales.TaskBoardBlocked(cx)
							}
							if it.kind == state.AttentionWorking {
								return cmp.Or(it.workingText, theme.AttentionLabel(cx, state.AttentionWorking))
							}
							switch it.kind {
							case state.AttentionPermission, state.AttentionQuestion, state.AttentionUsageLimited, state.AttentionFailed, state.AttentionReady:
								return theme.AttentionLabel(cx, it.kind)
							}
							if it.offline {
								return locales.HomeHostOffline(cx)
							}
							return ""
						}
						statusTint := func() core.Color {
							if item().blocked {
								return colors.Waiting()
							}
							switch item().kind {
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
						ageText := func() string {
							at := item().updatedAt
							if at.IsZero() {
								return ""
							}
							t := now.Get()
							if !item().remote {
								t = app.HostTime(t)
							}
							return phoneAge(cx, now.Get())(max(t.Sub(at), 0))
						}
						ageTint := func() core.Color {
							if item().unread {
								return colors.Unread()
							}
							return colors.Faint()
						}
						open := func() {
							it := item()
							if it.remote {
								app.OpenHostWorkspace(it.hw)
							} else {
								app.OpenAttention(it.ws.ID)
							}
							leave()
						}
						row := base.Button{
							TestID: "spaces-recent-row-" + key,
							LabelFunc: func() string {
								return phone.Spoken(item().title, statusWord(), item().contextName)
							},
							OnPress: func(core.PressEvent) { open() },
							Style:   core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10, MinHeight: core.Pt(56), Padding: core.Edges{Top: 8, Left: 12, Right: 10, Bottom: 8}},
							StyleFunc: func() core.Style {
								return core.Style{Active: &core.Style{Background: colors.Inset()}, FocusVisible: ui.FocusRing(-2)}
							},
							Children: []core.Node{
								lead,
								core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0), Gap: 2}, Children: []core.Node{
									core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8}, Children: []core.Node{
										phone.Label(func() string { return item().title }, phone.TypeBody.Merge(core.Style{FontWeight: ui.Semibold, FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}), colors.Text, 1),
										core.Show{When: func() bool { return item().unread }, Then: func(*core.Scope) core.Node {
											return core.View{Style: core.Style{Width: core.Pt(7), Height: core.Pt(7), CornerRadius: 3.5, FlexShrink: core.NoShrink}, StyleFunc: theme.Filled(colors.Unread)}
										}},
										core.Show{When: func() bool { return ageText() != "" }, Then: func(*core.Scope) core.Node {
											return phone.Label(ageText, phone.TypeMeta.Merge(core.Style{FlexShrink: core.NoShrink}), ageTint, 1)
										}},
									}},
									core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6}, Children: []core.Node{
										core.Show{When: func() bool { return statusWord() != "" }, Then: func(*core.Scope) core.Node {
											return phone.Label(statusWord, phone.TypeMeta.Merge(core.Style{FontWeight: ui.Semibold, FlexShrink: core.NoShrink}), statusTint, 1)
										}},
										phone.Label(func() string { return item().contextName }, phone.TypeMeta.Merge(core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}), colors.Muted, 1),
										core.Show{When: func() bool { return item().add > 0 }, Then: func(*core.Scope) core.Node {
											return phone.Label(func() string { return "+" + strconv.Itoa(item().add) }, phone.TypeMono.Merge(core.Style{LineHeight: 18, FlexShrink: core.NoShrink}), colors.AddText, 1)
										}},
										core.Show{When: func() bool { return item().del > 0 }, Then: func(*core.Scope) core.Node {
											return phone.Label(func() string { return "−" + strconv.Itoa(item().del) }, phone.TypeMono.Merge(core.Style{LineHeight: 18, FlexShrink: core.NoShrink}), colors.DelText, 1)
										}},
									}},
								}},
								phone.Push(cx),
							},
						}
						return core.Group{row, phone.Hairline(cx, 58)}
					}),
				},
			},
		}}
	}}
}
