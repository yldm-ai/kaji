package state

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type inboxPrevEntry struct {
	text string
	at   time.Time
}

type inboxScratch struct {
	wsSpan      map[string]idxSpan
	nextIdx     []int
	previewBest map[string]inboxPrevEntry
	workStarts  map[string]workStart
	metas       []rankMeta
	sortedMetas []rankMeta
	bucketOf    []uint8
	idxSlab     []int
}

var inboxScratchPool = sync.Pool{
	New: func() any {
		return &inboxScratch{
			wsSpan:      make(map[string]idxSpan, 64),
			previewBest: make(map[string]inboxPrevEntry, 64),
			workStarts:  make(map[string]workStart, 32),
		}
	},
}

// Sections of the sidebar's status list, in the order it shows them (Cindy task inbox, split by the attention ranking): Drafts are workspaces nothing was started in yet, Pinned the ones the user pinned, Needs you waits on a permission or an answer, Failed on a look at an error or a usage limit, Ready holds finished work until the user marks it Done, Working is the session's or an automation's move, Snoozed waits for its wake time, Done holds completed and archived workspaces.
const (
	InboxDrafts   = "drafts"
	InboxPinned   = "pinned"
	InboxNeedsYou = "needs"
	InboxFailed   = "failed"
	InboxReady    = "ready"
	InboxWorking  = "working"
	InboxSnoozed  = "snoozed"
	InboxDone     = "done"
)

var inboxSectionOrder = []string{InboxDrafts, InboxPinned, InboxNeedsYou, InboxFailed, InboxReady, InboxWorking, InboxSnoozed, InboxDone}

// inboxAttentionSections are the sections whose rows wait on the user, in order: Done and mod+shift+u walk them (inboxNeedsOrder).
var inboxAttentionSections = []string{InboxNeedsYou, InboxFailed, InboxReady}

// inboxCollapsedByDefault lists the sections that start collapsed: Working needs nothing from the user, Snoozed waits for later, and Done grows with every archive.
var inboxCollapsedByDefault = map[string]bool{"inbox:" + InboxWorking: true, "inbox:" + InboxSnoozed: true, "inbox:" + InboxDone: true}

// InboxSessionSection is one session's inbox section: InboxNeedsYou while it waits on the user or has an unread finish or error, InboxWorking while it runs or waits for a usage limit to reset, "" once settled and read. Bots and the sidebar inbox share it through SessionAttention, so the two cannot disagree on who needs the user.
func InboxSessionSection(a protocol.SessionSnapshot) string {
	switch k := SessionAttention(a); {
	case k.NeedsUser():
		return InboxNeedsYou
	case k == AttentionWorking, k == AttentionUsageLimited:
		return InboxWorking
	}
	return ""
}

// InboxSessions splits sessions into the Needs you and Working lists of the Bots screen, each most recently active first; sessions of a workspace snoozed at now wait with it.
func InboxSessions(sessions []protocol.SessionSnapshot, workspaces []protocol.Workspace, now time.Time) (needs, working []protocol.SessionSnapshot) {
	var snoozed map[string]bool
	for i := range workspaces {
		if workspaces[i].IsSnoozed(now) {
			if snoozed == nil {
				snoozed = make(map[string]bool)
			}
			snoozed[workspaces[i].ID] = true
		}
	}
	needs, working = []protocol.SessionSnapshot{}, []protocol.SessionSnapshot{}
	for i := range sessions {
		a := &sessions[i]
		if len(snoozed) > 0 && snoozed[a.WorkspaceID] {
			continue
		}
		switch k := sessionAttentionPtr(a); {
		case k.NeedsUser():
			needs = append(needs, *a)
		case k == AttentionWorking, k == AttentionUsageLimited:
			working = append(working, *a)
		}
	}
	newest := func(list []protocol.SessionSnapshot) {
		if len(list) > 1 {
			slices.SortStableFunc(list, func(a, b protocol.SessionSnapshot) int {
				return b.UpdatedAt.Compare(a.UpdatedAt)
			})
		}
	}
	newest(needs)
	newest(working)
	return needs, working
}

// AutomatedWorkspaces returns the workspaces an active automation still works on: an unpaused, unfinished schedule that targets one of their sessions or runs in them, or a session's watch on an open PR. Done only marks these read, since archiving would recycle the worktree the automation's next round needs (Cindy task inbox).
func AutomatedWorkspaces(schedules []protocol.Schedule, watches []protocol.ChangeRequestWatch, sessions []protocol.SessionSnapshot) map[string]bool {
	sessionWS := make(map[string]string, len(sessions))
	for _, a := range sessions {
		if !a.Archived {
			sessionWS[a.ID] = a.WorkspaceID
		}
	}
	out := map[string]bool{}
	for _, sc := range schedules {
		if sc.Paused || sc.Completed {
			continue
		}
		if ws := sessionWS[sc.SessionInUse()]; ws != "" {
			out[ws] = true
			continue
		}
		if sc.TargetsSession() {
			continue
		}
		if sc.Isolation == "" && sc.WorkspaceID != "" {
			out[sc.WorkspaceID] = true
		}
	}
	for _, w := range watches {
		if w.State != "" && w.State != "open" {
			continue
		}
		if ws := sessionWS[w.SessionID]; ws != "" {
			out[ws] = true
		}
	}
	return out
}

// InboxWorkspaceSection places a workspace in the status list from its attention kind (attentionInboxSection): a permission or a question is Needs you, an error or a usage limit Failed, finished work Ready; otherwise running sessions or an active automation make it Working; an idle, read workspace stays in Ready until the user marks it Done, as Cindy's inbox keeps it. Drafts and Pinned are BuildInbox's, as they depend on the other workspaces' sessions and the pin.
func InboxWorkspaceSection(w protocol.Workspace, sessions []protocol.SessionSnapshot, automated bool, now time.Time) string {
	if w.Archived {
		return InboxDone
	}
	kind, _, _ := WorkspaceAttention(w, sessions, now)
	return attentionInboxSection(kind, automated)
}

// InboxInput is what the status list projection reads.
type InboxInput struct {
	Workspaces []protocol.Workspace
	Sessions   []protocol.SessionSnapshot
	Automated  map[string]bool
	Completed  map[string]bool
	// Starts is when the work of the workspaces began (HomeState.workStarts), as the sessions' snapshots tell when nil.
	Starts         map[string]workStart
	Query          string
	SearchSessions bool
	LabelID        string
	Now            time.Time
}

// BuildInbox projects workspaces into the sidebar's status list through the attention ranking (RankWorkspaces), the sidebar's one list. A workspace without sessions that no automation works on is a Draft, and a pinned one stays in Pinned whatever its state, until either is archived or snoozed. Needs you is always present, so its empty state can show; the other sections only when they have rows. Needs you, Failed and Ready list by rank: the longest waiting first within a kind, then idle workspaces most recently active first. Working lists the one that began last first and Drafts the newest, neither of which an update moves, Pinned by rank, Snoozed the next to wake first, Done the most recently archived first.
func BuildInbox(in InboxInput) []SidebarSection {
	matcher := NewSearchMatcher(in.Query)
	hasQuery := !matcher.Empty()

	sc := inboxScratchPool.Get().(*inboxScratch)
	defer func() {
		clear(sc.wsSpan)
		if len(sc.previewBest) > 0 {
			clear(sc.previewBest)
		}
		if len(sc.workStarts) > 0 {
			clear(sc.workStarts)
		}
		sc.metas = sc.metas[:0]
		inboxScratchPool.Put(sc)
	}()

	// Single pass over Sessions builds workspace session linked list and (when querying) latest preview text per workspace.
	wsSpan := sc.wsSpan
	if cap(sc.nextIdx) < len(in.Sessions) {
		sc.nextIdx = make([]int, len(in.Sessions))
	} else {
		sc.nextIdx = sc.nextIdx[:len(in.Sessions)]
	}
	nextIdx := sc.nextIdx
	previewBest := sc.previewBest
	for i := range in.Sessions {
		nextIdx[i] = -1
		a := &in.Sessions[i]
		wsID := a.WorkspaceID
		if sp, ok := wsSpan[wsID]; ok {
			nextIdx[sp.tail] = i
			sp.tail = i
			wsSpan[wsID] = sp
		} else {
			wsSpan[wsID] = idxSpan{head: i, tail: i}
		}
		if hasQuery && !in.SearchSessions && a.ParentSessionID == "" && a.LastAssistantText != "" {
			cur, ok := previewBest[wsID]
			if !ok || a.UpdatedAt.After(cur.at) {
				previewBest[wsID] = inboxPrevEntry{text: a.LastAssistantText, at: a.UpdatedAt}
			}
		}
	}

	// Filter and rank lightweight rankMeta directly (zero Top SessionSnapshot copies, zero intermediate []protocol.Workspace copy).
	if cap(sc.metas) < len(in.Workspaces) {
		sc.metas = make([]rankMeta, 0, len(in.Workspaces))
	} else {
		sc.metas = sc.metas[:0]
	}
	metas := sc.metas
	for wi := range in.Workspaces {
		w := &in.Workspaces[wi]
		if in.LabelID != "" && !containsID(w.LabelIDs, in.LabelID) {
			continue
		}
		if hasQuery && in.SearchSessions {
			if !matcher.matchesWorkspaceIndexed(w, "", in.Sessions, wsSpan, nextIdx) {
				continue
			}
		} else if hasQuery {
			preview := previewBest[w.ID].text
			if !matcher.Matches4(w.Title, w.Branch, w.Cwd, preview) {
				continue
			}
		}
		metas = append(metas, rankWorkspaceMeta(0, wi, w, in.Sessions, wsSpan, nextIdx, nil, in.Now, false))
	}
	sc.metas = metas
	starts := in.Starts
	if starts == nil {
		fillWorkStarts(sc.workStarts, nil, in.Sessions, nil, nil)
		starts = sc.workStarts
	}
	setBegan(metas, starts, "", in.Workspaces)
	metas = sortRankMetasBucketed(metas, &sc.sortedMetas)

	// Map each ranked workspace to its inbox bucket index [0..7] without copying protocol.Workspace structs yet.
	const (
		bDrafts = iota
		bPinned
		bNeedsYou
		bFailed
		bReady
		bWorking
		bSnoozed
		bDone
		bCount
	)
	var counts [bCount]int
	if cap(sc.bucketOf) < len(metas) {
		sc.bucketOf = make([]uint8, len(metas))
	} else {
		sc.bucketOf = sc.bucketOf[:len(metas)]
	}
	bucketOf := sc.bucketOf
	for i := range metas {
		m := &metas[i]
		w := &in.Workspaces[m.wsIdx]
		automated := in.Automated[w.ID]
		var b uint8
		switch {
		case w.Archived || in.Completed[w.ID]:
			b = bDone
		case m.kind == AttentionSnoozed:
			b = bSnoozed
		case w.Pinned:
			b = bPinned
		case !m.started && !automated:
			b = bDrafts
		default:
			switch attentionInboxSection(m.kind, automated) {
			case InboxNeedsYou:
				b = bNeedsYou
			case InboxFailed:
				b = bFailed
			case InboxWorking:
				b = bWorking
			case InboxSnoozed:
				b = bSnoozed
			default:
				b = bReady
			}
		}
		bucketOf[i] = b
		counts[b]++
	}
	// Partition pooled index slab for per-bucket meta indices and allocate one flat workspace slab for output sections.
	if cap(sc.idxSlab) < len(metas) {
		sc.idxSlab = make([]int, len(metas))
	} else {
		sc.idxSlab = sc.idxSlab[:len(metas)]
	}
	idxSlab := sc.idxSlab
	var bIdx [bCount][]int
	off := 0
	for b := 0; b < bCount; b++ {
		if counts[b] > 0 {
			bIdx[b] = idxSlab[off : off : off+counts[b]]
			off += counts[b]
		}
	}
	for i, b := range bucketOf {
		bIdx[b] = append(bIdx[b], i)
	}
	for _, b := range [2]int{bDrafts, bWorking} {
		if rows := bIdx[b]; len(rows) > 1 {
			slices.SortStableFunc(rows, func(a, b int) int { return metas[a].newestFirst(&metas[b]) })
		}
	}
	if rows := bIdx[bSnoozed]; len(rows) > 1 {
		slices.SortStableFunc(rows, func(a, b int) int {
			return in.Workspaces[metas[a].wsIdx].SnoozedUntil.Compare(*in.Workspaces[metas[b].wsIdx].SnoozedUntil)
		})
	}
	if rows := bIdx[bDone]; len(rows) > 1 {
		archivedAt := func(mi int) time.Time {
			w := &in.Workspaces[metas[mi].wsIdx]
			if w.ArchivedAt != nil {
				return *w.ArchivedAt
			}
			return metas[mi].since
		}
		slices.SortStableFunc(rows, func(a, b int) int { return archivedAt(b).Compare(archivedAt(a)) })
	}

	wsSlab := make([]protocol.Workspace, len(metas))
	wsOff := 0
	out := make([]SidebarSection, 0, bCount)
	for b, sec := range inboxSectionOrder {
		rows := bIdx[b]
		if sec != InboxNeedsYou && len(rows) == 0 {
			continue
		}
		var wsSlice []protocol.Workspace
		if len(rows) > 0 {
			wsSlice = wsSlab[wsOff : wsOff+len(rows) : wsOff+len(rows)]
			for i, mi := range rows {
				wsSlice[i] = in.Workspaces[metas[mi].wsIdx]
			}
			wsOff += len(rows)
		}
		out = append(out, SidebarSection{Kind: "inbox", Key: "inbox:" + sec, Name: sec, Workspaces: wsSlice})
	}
	return out
}

// WorkspacePreview is the inbox row's preview line: the last reply of the workspace's most recently active top-level session that has one.
func WorkspacePreview(sessions []protocol.SessionSnapshot, wsID string) string {
	var text string
	var at time.Time
	for _, a := range sessions {
		if a.WorkspaceID != wsID || a.ParentSessionID != "" || a.LastAssistantText == "" {
			continue
		}
		if text == "" || a.UpdatedAt.After(at) {
			text, at = a.LastAssistantText, a.UpdatedAt
		}
	}
	return text
}

type freezeFreshMeta struct {
	secKey   string
	ws       *protocol.Workspace
	depth    int
	children int
}

type freezeLayoutScratch struct {
	freshByID map[string]freezeFreshMeta
	meta      map[string]SidebarSection
	placed    map[string]struct{}
	rows      map[string][]*protocol.Workspace
	keys      []string
	ptrSlab   []*protocol.Workspace
	moved     []*protocol.Workspace
}

var (
	freezeLayoutScratchPool = sync.Pool{
		New: func() any {
			return &freezeLayoutScratch{
				freshByID: make(map[string]freezeFreshMeta, 64),
				meta:      make(map[string]SidebarSection, 16),
				placed:    make(map[string]struct{}, 64),
				rows:      make(map[string][]*protocol.Workspace, 16),
			}
		},
	}
	pendingFrozenSetPool = sync.Pool{
		New: func() any {
			return make(map[string]struct{}, 64)
		},
	}
)

// FreezeLayout keeps rows where frozen had them while the sidebar holds its layout (FreezeReason), so rows do not jump under the pointer, the keyboard focus or a held mod (Cindy taskInboxPlacement freezeInboxLayout). Rows still show their fresh data; a row the user moved into the inbox's Snoozed or Done takes effect at once (Done at the top, Snoozed at the end), and so does one the user gave another topic (after the row before it); rows that are gone leave, and new rows wait until the freeze ends (PendingWhileFrozen counts them). Sections keep frozen's order, one only fresh has joins after the fresh section before it, and a section left without rows goes, except the inbox's Needs you, which always shows.
func FreezeLayout(fresh, frozen []SidebarSection) []SidebarSection {
	totalFresh := 0
	for i := range fresh {
		totalFresh += len(fresh[i].Workspaces)
	}
	sc := freezeLayoutScratchPool.Get().(*freezeLayoutScratch)
	defer func() {
		clear(sc.freshByID)
		clear(sc.meta)
		clear(sc.placed)
		clear(sc.rows)
		sc.keys = sc.keys[:0]
		clear(sc.ptrSlab)
		sc.ptrSlab = sc.ptrSlab[:0]
		clear(sc.moved)
		sc.moved = sc.moved[:0]
		freezeLayoutScratchPool.Put(sc)
	}()

	freshByID := sc.freshByID
	meta := sc.meta
	for i := range frozen {
		meta[frozen[i].Key] = frozen[i]
	}
	for i := range fresh {
		sec := &fresh[i]
		meta[sec.Key] = *sec
		hasDepth := sec.Depth != nil
		hasChildren := sec.Children != nil
		for j := range sec.Workspaces {
			w := &sec.Workspaces[j]
			fm := freezeFreshMeta{secKey: sec.Key, ws: w}
			if hasDepth {
				fm.depth = sec.Depth[w.ID]
			}
			if hasChildren {
				fm.children = sec.Children[w.ID]
			}
			freshByID[w.ID] = fm
		}
	}
	explicit := func(key string) bool { return key == "inbox:"+InboxSnoozed || key == "inbox:"+InboxDone }
	// userTopic reports a row in a topic of the user's choice: nobody else puts one there or takes it out, so that it moved means that the user moved it.
	userTopic := func(sec SidebarSection, w *protocol.Workspace) bool {
		return sec.Kind == "topic" && w.TopicSource == protocol.TitleSourceUser
	}
	var left []string // the rows that the user moved to another topic
	placed := sc.placed
	rows := sc.rows
	keys := sc.keys[:0]
	ptrSlab := sc.ptrSlab[:0]
	totalKept := 0
	for i := range frozen {
		sec := &frozen[i]
		keys = append(keys, sec.Key)
		if len(sec.Workspaces) == 0 {
			continue
		}
		start := len(ptrSlab)
		for j := range sec.Workspaces {
			id := sec.Workspaces[j].ID
			fm, ok := freshByID[id]
			if !ok || (fm.secKey != sec.Key && (explicit(fm.secKey) || userTopic(meta[fm.secKey], fm.ws))) {
				if ok {
					left = append(left, id)
				}
				continue
			}
			ptrSlab = append(ptrSlab, fm.ws)
			placed[id] = struct{}{}
		}
		if len(ptrSlab) > start {
			rows[sec.Key] = ptrSlab[start:len(ptrSlab):len(ptrSlab)]
			totalKept += len(ptrSlab) - start
		}
	}
	sc.ptrSlab = ptrSlab

	after := -1
	for i := range fresh {
		k := fresh[i].Key
		if idx := slices.Index(keys, k); idx >= 0 {
			after = idx
			continue
		}
		after++
		keys = slices.Insert(keys, after, k)
	}
	sc.keys = keys

	moved := sc.moved[:0]
	for i := range fresh {
		sec := &fresh[i]
		if sec.Kind == "topic" && len(left) > 0 {
			at := 0
			for j := range sec.Workspaces {
				w := &sec.Workspaces[j]
				if slices.Contains(left, w.ID) {
					rows[sec.Key] = slices.Insert(rows[sec.Key], at, w)
					totalKept++
				}
				if idx := slices.Index(rows[sec.Key], w); idx >= 0 {
					at = idx + 1
				}
			}
		}
		if !explicit(sec.Key) {
			continue
		}
		start := len(moved)
		for j := range sec.Workspaces {
			w := &sec.Workspaces[j]
			if _, ok := placed[w.ID]; !ok {
				moved = append(moved, w)
			}
		}
		if len(moved) == start {
			continue
		}
		added := moved[start:len(moved):len(moved)]
		totalKept += len(added)
		existing := rows[sec.Key]
		if len(existing) == 0 {
			rows[sec.Key] = added
		} else if sec.Key == "inbox:"+InboxDone {
			combined := make([]*protocol.Workspace, len(added)+len(existing))
			copy(combined, added)
			copy(combined[len(added):], existing)
			rows[sec.Key] = combined
		} else {
			combined := make([]*protocol.Workspace, len(existing)+len(added))
			copy(combined, existing)
			copy(combined[len(existing):], added)
			rows[sec.Key] = combined
		}
	}
	sc.moved = moved

	var wsSlab []protocol.Workspace
	if totalKept > 0 {
		wsSlab = make([]protocol.Workspace, totalKept)
	}
	wsOff := 0
	out := make([]SidebarSection, 0, len(keys))
	for _, key := range keys {
		ptrs := rows[key]
		if key != "inbox:"+InboxNeedsYou && len(ptrs) == 0 {
			continue
		}
		sec := meta[key]
		if len(ptrs) > 0 {
			ws := wsSlab[wsOff : wsOff+len(ptrs) : wsOff+len(ptrs)]
			for j, p := range ptrs {
				ws[j] = *p
			}
			wsOff += len(ptrs)
			sec.Workspaces = ws
			if sec.Depth != nil {
				sec.Depth = make(map[string]int, len(ws))
				sec.Children = make(map[string]int, len(ws))
				for j := range ws {
					id := ws[j].ID
					fm := freshByID[id]
					sec.Depth[id] = fm.depth
					if fm.children > 0 {
						sec.Children[id] = fm.children
					}
				}
			}
		} else {
			sec.Workspaces = nil
		}
		out = append(out, sec)
	}
	return out
}

// FreezeInboxLayout is FreezeLayout under its first name.
func FreezeInboxLayout(fresh, frozen []SidebarSection) []SidebarSection {
	return FreezeLayout(fresh, frozen)
}

// PendingWhileFrozen counts the rows of fresh that shown, the frozen layout on screen, holds back until the freeze ends.
func PendingWhileFrozen(fresh, shown []SidebarSection) int {
	on := pendingFrozenSetPool.Get().(map[string]struct{})
	defer func() {
		clear(on)
		pendingFrozenSetPool.Put(on)
	}()
	for i := range shown {
		ws := shown[i].Workspaces
		for j := range ws {
			on[ws[j].ID] = struct{}{}
		}
	}
	n := 0
	for i := range fresh {
		ws := fresh[i].Workspaces
		for j := range ws {
			if _, ok := on[ws[j].ID]; !ok {
				n++
			}
		}
	}
	return n
}

// NextAfterDone picks the workspace to open after Done on wsID: the Needs you row after it in visible order, the one before it when it was last, "" when it was the only one (or not in the list).
func NextAfterDone(needs []string, wsID string) string {
	for i, id := range needs {
		if id != wsID {
			continue
		}
		if i+1 < len(needs) {
			return needs[i+1]
		}
		if i > 0 {
			return needs[i-1]
		}
		return ""
	}
	return ""
}

// nextNeeding is NextAfterDone, or the first of needs when wsID was not among them.
func nextNeeding(needs []string, wsID string) string {
	if len(needs) > 0 && !slices.Contains(needs, wsID) {
		return needs[0]
	}
	return NextAfterDone(needs, wsID)
}

// NextAttention picks the next Needs you workspace after current in visible order, wrapping around; "" when nothing needs the user.
func NextAttention(needs []string, current string) string {
	if len(needs) == 0 {
		return ""
	}
	for i, id := range needs {
		if id == current {
			return needs[(i+1)%len(needs)]
		}
	}
	return needs[0]
}

// --- Snooze presets (Cindy taskSnoozeOptions, T3 Code Sidebar.snooze) ---

// Snooze preset IDs, in the order the menu lists them.
const (
	SnoozeOneHour    = "1h"
	SnoozeThreeHours = "3h"
	SnoozeTonight    = "tonight"
	SnoozeTomorrow   = "tomorrow"
	SnoozeNextWeek   = "next_week"
)

// SnoozePreset is one quick snooze choice and the wake time it saves.
type SnoozePreset struct {
	ID    string
	Until time.Time
}

// SnoozePresets computes the quick choices at now, in now's time zone: in 1 hour, in 3 hours, tonight at 18:00 (left out once 18:00 has passed), tomorrow at 09:00 and next Monday at 09:00. Calendar presets keep their clock time across daylight saving changes.
func SnoozePresets(now time.Time) []SnoozePreset {
	y, m, d := now.Date()
	loc := now.Location()
	out := []SnoozePreset{
		{ID: SnoozeOneHour, Until: now.Add(time.Hour)},
		{ID: SnoozeThreeHours, Until: now.Add(3 * time.Hour)},
	}
	if tonight := time.Date(y, m, d, 18, 0, 0, 0, loc); now.Before(tonight) {
		out = append(out, SnoozePreset{ID: SnoozeTonight, Until: tonight})
	}
	out = append(out, SnoozePreset{ID: SnoozeTomorrow, Until: time.Date(y, m, d+1, 9, 0, 0, 0, loc)})
	days := (8 - int(now.Weekday())) % 7
	switch days {
	case 0:
		days = 7
	case 1:
		// On a Sunday next week begins tomorrow, at the same time.
		return out
	}
	out = append(out, SnoozePreset{ID: SnoozeNextWeek, Until: time.Date(y, m, d+days, 9, 0, 0, 0, loc)})
	return out
}

// ValidCustomSnooze reports whether a custom wake time can be saved: in the future and within a year.
func ValidCustomSnooze(t, now time.Time) bool {
	return t.After(now) && t.Sub(now) <= protocol.MaxSnoozeAhead
}

// Wake time label kinds for SnoozeWakeKind.
const (
	WakeToday    = "today"
	WakeTomorrow = "tomorrow"
	WakeLater    = "later"
)

// SnoozeWakeKind says how to name a wake time relative to now: today, tomorrow or a later date.
func SnoozeWakeKind(t, now time.Time) string {
	t = t.In(now.Location())
	y, m, d := now.Date()
	ty, tm, td := t.Date()
	if ty == y && tm == m && td == d {
		return WakeToday
	}
	if tomorrow := time.Date(y, m, d+1, 0, 0, 0, 0, now.Location()); ty == tomorrow.Year() && tm == tomorrow.Month() && td == tomorrow.Day() {
		return WakeTomorrow
	}
	return WakeLater
}

// --- Inbox actions ---

// SnoozeWorkspace snoozes the workspace until until, or until woken when indefinite.
func (s *AppState) SnoozeWorkspace(workspaceID string, until time.Time, indefinite bool) {
	req := protocol.WorkspaceSnoozeRequest{WorkspaceID: workspaceID, Indefinite: indefinite}
	if !indefinite {
		u := until
		req.Until = &u
	}
	s.setWorkspaceSnooze(req)
}

// WakeWorkspace ends the workspace's snooze now.
func (s *AppState) WakeWorkspace(workspaceID string) {
	s.setWorkspaceSnooze(protocol.WorkspaceSnoozeRequest{WorkspaceID: workspaceID, Clear: true})
}

func (s *AppState) setWorkspaceSnooze(req protocol.WorkspaceSnoozeRequest) {
	cl := s.askedClient()
	if cl == nil || req.WorkspaceID == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		ws, err := cl.SetWorkspaceSnooze(ctx, req)
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			s.upsertWorkspace(ws)
		})
	}()
}

// inboxNeedsOrder is the rows of the status list that wait on the user (inboxAttentionSections), in the order it shows them right now, held in place while the sidebar shows it frozen.
func (sh *ShellUIState) inboxNeedsOrder() []string {
	secs := sh.InboxSections()
	if sh.GroupingNow() == SidebarGroupStatus {
		secs = sh.SidebarSections()
	}
	var ids []string
	for _, name := range inboxAttentionSections {
		for _, sec := range secs {
			if sec.Key != "inbox:"+name {
				continue
			}
			for _, w := range sec.Workspaces {
				ids = append(ids, w.ID)
			}
		}
	}
	return ids
}

// DoneWorkspace completes a settled task and selects the adjacent pending workspace.
func (sh *ShellUIState) DoneWorkspace(wsID string) { sh.DoneWorkspaces([]string{wsID}) }

// DoneAndNext is Done on the open workspace followed by OpenAttention on the workspace Done opens next, the next one that needs the user (workspace.done_next). It reports false when no workspace is open.
func (sh *ShellUIState) DoneAndNext() bool {
	app := sh.app
	wsID := app.SelectedWorkspaceID.GetUntracked()
	if app.ActiveNav.GetUntracked() != NavWorkspace || wsID == "" {
		return false
	}
	sh.DoneWorkspace(wsID)
	if next := app.SelectedWorkspaceID.GetUntracked(); next != "" && next != wsID {
		app.OpenAttention(next)
	}
	return true
}

// NavigateNextAttention opens the next workspace that needs the user, in the inbox's order, on the session that waits there (workspace.navigate.next_attention).
func (sh *ShellUIState) NavigateNextAttention() {
	if next := NextAttention(sh.untrackedNeedsOrder(), sh.app.SelectedWorkspaceID.GetUntracked()); next != "" {
		sh.app.OpenAttention(next)
	}
}

func (sh *ShellUIState) untrackedNeedsOrder() []string {
	return core.Untracked(sh.app.Scope, sh.inboxNeedsOrder)
}

func (sh *ShellUIState) automatedUntracked() map[string]bool {
	app := sh.app
	return AutomatedWorkspaces(app.Schedules.GetUntracked(), sh.ChangeRequestWatches.GetUntracked(), app.Sessions.GetUntracked())
}

type cachedInboxSections struct {
	sections []SidebarSection
	nextWake time.Time
}

func earliestSnoozeWake(workspaces []protocol.Workspace, now time.Time) time.Time {
	var next time.Time
	for i := range workspaces {
		u := workspaces[i].SnoozedUntil
		if u == nil || protocol.IsSnoozeIndefinite(u) || !u.After(now) {
			continue
		}
		if next.IsZero() || u.Before(next) {
			next = *u
		}
	}
	return next
}

func (sh *ShellUIState) computeInboxSections() cachedInboxSections {
	app := sh.app
	sessions := app.Sessions.Get()
	hidden := sh.HiddenProvenance.Get()
	allWS := app.Workspaces.Get()
	var shown []protocol.Workspace
	if len(hidden) == 0 {
		shown = allWS
	} else {
		prov := newProvenanceIndex(sessions, hidden)
		shown = make([]protocol.Workspace, 0, len(allWS))
		for i := range allWS {
			if !prov.hiddenWorkspace(allWS[i]) {
				shown = append(shown, allWS[i])
			}
		}
	}
	completed := sh.completedWorkspaces()
	var automated map[string]bool
	scheds := app.Schedules.Get()
	watches := sh.ChangeRequestWatches.Get()
	if len(scheds) > 0 || len(watches) > 0 {
		automated = AutomatedWorkspaces(scheds, watches, sessions)
	}
	now := time.Now()
	secs := BuildInbox(InboxInput{
		Workspaces: shown, Completed: completed,
		Sessions:       sessions,
		Automated:      automated,
		Starts:         app.Home.workStarts.Get(),
		Query:          app.SidebarFilter.Get(),
		SearchSessions: app.Workbench(),
		LabelID:        app.SelectedLabelID.Get(),
		Now:            now,
	})
	return cachedInboxSections{
		sections: secs,
		nextWake: earliestSnoozeWake(shown, now),
	}
}

// InboxSections is the status list of the sidebar's workspaces, those the provenance filters hide left out (tracked); SidebarSections holds it in place while the sidebar is frozen.
func (sh *ShellUIState) InboxSections() []SidebarSection {
	if sh.inboxSections != nil {
		cached := sh.inboxSections.Get()
		if cached.nextWake.IsZero() || time.Now().Before(cached.nextWake) {
			return cached.sections
		}
	}
	return sh.computeInboxSections().sections
}

// refreshChangeRequestWatches loads the PR watches the inbox counts as active automation; the daemon pushes changes afterwards.
func (sh *ShellUIState) refreshChangeRequestWatches(ctx context.Context) {
	cl := sh.app.Client()
	if cl == nil {
		return
	}
	if list, err := cl.ListChangeRequestWatches(ctx, ""); err == nil {
		sh.app.Scope.Post(func() {
			if sh.app.Client() == cl {
				sh.ChangeRequestWatches.Set(list)
			}
		})
	}
}
