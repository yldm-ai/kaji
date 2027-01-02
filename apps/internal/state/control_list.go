package state

import (
	"cmp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

type controlHostScratch struct {
	wsIdx    map[string]int
	liveIdx  map[string]int
	intBuf   []int
	owned    [][]string
	keySpans []int // packed pairs: (start, end) into keySlab for row keys and request keys
}

var controlHostScratchPool = sync.Pool{
	New: func() any {
		return &controlHostScratch{
			wsIdx:   make(map[string]int, 64),
			liveIdx: make(map[string]int, 128),
		}
	},
}

var controlCardedPool = sync.Pool{
	New: func() any {
		return make(map[string]struct{}, 64)
	},
}

// The phone's Control list has one row for everything that works for the user. Three things can own a row, and what one owns shows nowhere else:
//   - a mission owns its workspace, the workspaces under it, and the sessions in its seats and tasks;
//   - a bot owns the workspace of its home session;
//   - any other workspace is a row by itself, with its sessions, their sub-agents and their side chats.
// A row follows its owner and not a session, so it stays the same row while another session of the workspace takes over.

// ControlOwner is what a row stands for.
type ControlOwner int

const (
	ControlWorkspace ControlOwner = iota
	ControlMission
	ControlBot
)

// ControlRow is one row of the list.
type ControlRow struct {
	// Key identifies the row: "workspace:", "mission:" or "bot:" and the owner's ID, a remote host's under its RemoteHostKey.
	Key   string
	Owner ControlOwner
	// HostID is the remote host the row belongs to, "" for the active one, and Offline marks a host that is away, the active one only as AppState.ActiveHostAway has it.
	HostID  string
	Offline bool
	// Workspace is the zero one for a mission still waiting for its own.
	Workspace protocol.Workspace
	// Session carries the row's Kind: the top-level session that waits, failed, works or finished, else the one that was active last.
	Session protocol.SessionSnapshot
	Mission protocol.BotItem
	Bot     protocol.Bot
	// Staff is the person who does the work, the zero one when it is nobody of the company.
	Staff protocol.StudioEmployee
	Kind  AttentionKind
	// Status is StatusBlocked or the row's status in the words of the task ledger: protocol.TaskRunning, TaskNeedsInput, TaskDone, TaskFailed or TaskArchived. Every row has exactly one, also a snoozed one and one of a host that is away, whose status is the last known.
	Status string
	// HostName names the host of an archived row, which can be one the app does not list.
	HostName string
	// Requests are what the row asks, the oldest first. A row can wait without one: a mission stopped for its owner, or a session whose request has not arrived. A snoozed row keeps them, as its conversation can still answer, but neither waits nor has a card in the deck.
	Requests []ControlRequest
	// At is when the row's last turn event was: it asked, finished, failed or started, or the user wrote.
	At time.Time
	// Queued is how many messages wait for the row's sessions to finish.
	Queued int
	// workspaces are the IDs of the workspaces the row stands for.
	workspaces []string
}

// ControlRequestKind is what a request asks.
type ControlRequestKind int

const (
	ControlPermission ControlRequestKind = iota
	ControlQuestion
	ControlPlan
	// ControlAccept is a mission whose result waits to be accepted.
	ControlAccept
)

// ControlRequest is one thing a row asks of the user.
type ControlRequest struct {
	Key string
	// Row is the Key of the row that asks.
	Row  string
	Kind ControlRequestKind
	// Card is the permission, question or plan, for AppState.DecidePermission, ApproveCard and DenyCard.
	Card SlotCard
	// Mission is what ControlAccept asks about.
	Mission protocol.BotItem
	Since   time.Time
}

// StatusBlocked is the status of a row that needs somebody but has no request that can be answered now: its session stopped after saying what it needs, or the host of its request is away. The task ledger counts both as TaskNeedsInput, and the control center leaves both out of needsInput.
const StatusBlocked = "blocked"

// Waits reports whether an answer of the user is awaited and can reach the row, as in the control center's needsInput.
func (r ControlRow) Waits() bool {
	return r.Kind != AttentionSnoozed && r.Status == protocol.TaskNeedsInput
}

// NeedsSomebody reports whether the row waits for an answer or is blocked.
func (r ControlRow) NeedsSomebody() bool {
	return r.Waits() || r.Kind != AttentionSnoozed && r.Status == StatusBlocked
}

// ControlInput is what BuildControlList reads.
type ControlInput struct {
	Origin     string // the active host's ID, which answers are tied to
	Workspaces []protocol.Workspace
	Sessions   []protocol.SessionSnapshot
	Remote     []RemoteHost
	Missions   []protocol.BotItem
	Staff      []protocol.StudioEmployee
	Bots       []protocol.Bot
	// Completed are the active host's workspaces the user marked Done.
	Completed map[string]bool
	// Kept says that the lists of the active host can be the phone's copy, which has no requests. The mark of one counts as a request then.
	Kept bool
	// Away says that the active host itself is gone (AppState.ActiveHostAway), so that no answer reaches what waits there.
	Away  bool
	Clock *TurnClock
	Now   time.Time
}

// BuildControlList builds the rows of every host, the last turn event first.
func BuildControlList(in ControlInput) []ControlRow {
	active := RemoteHost{Workspaces: in.Workspaces, Sessions: in.Sessions}
	if in.Away {
		active.Status = RemoteOffline
	}
	rows := controlHost(in, active)
	in.Missions, in.Staff, in.Bots, in.Completed = nil, nil, nil, nil
	for _, h := range in.Remote {
		rows = append(rows, controlHost(in, h)...)
	}
	if len(rows) <= 1 {
		return rows
	}
	// Sort lightweight L1-resident keys and apply in-place via cycle permutation to avoid touching 1.8 KB ControlRow cache lines during sort.
	type rowOrderKey struct {
		idx  int
		sec  int64
		nsec int32
	}
	var orderBuf [256]rowOrderKey
	var order []rowOrderKey
	if len(rows) <= len(orderBuf) {
		order = orderBuf[:len(rows)]
	} else {
		order = make([]rowOrderKey, len(rows))
	}
	for i := range rows {
		at := rows[i].At
		order[i] = rowOrderKey{idx: i, sec: at.Unix(), nsec: int32(at.Nanosecond())}
	}
	slices.SortFunc(order, func(a, b rowOrderKey) int {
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
		if c := cmp.Compare(rows[a.idx].Key, rows[b.idx].Key); c != 0 {
			return c
		}
		return cmp.Compare(a.idx, b.idx)
	})
	for i := range order {
		if order[i].idx < 0 || order[i].idx == i {
			order[i].idx = -1
			continue
		}
		tmp := rows[i]
		dst := i
		for {
			src := order[dst].idx
			order[dst].idx = -1
			if src == i {
				rows[dst] = tmp
				break
			}
			rows[dst] = rows[src]
			dst = src
		}
	}
	return rows
}

// botChats are the conversations of each bot that ask or are at work and have no workspace with a row of its own, by their index in sessions. A bot has more than the one of its page: the daemon starts another when a bot asks it something while that one is busy or stopped.
func botChats(bots []protocol.Bot, sessions []protocol.SessionSnapshot, workspaces map[string]int) map[string][]int {
	if len(bots) == 0 {
		return nil
	}
	var out map[string][]int
	for i := range sessions {
		a := &sessions[i]
		id := a.Labels["kaji.bot_id"]
		if id == "" || a.Archived {
			continue
		}
		if _, ok := workspaces[a.WorkspaceID]; ok {
			continue
		}
		if len(a.PendingPermissions)+len(a.PendingQuestions) == 0 && (a.Labels["kaji.bot_role"] != "home" || !sessionWorkingPtr(a)) {
			continue
		}
		if out == nil {
			out = map[string][]int{}
		}
		out[id] = append(out[id], i)
	}
	return out
}

// controlHost builds the rows of host h, the active one when it has no ID.
func controlHost(in ControlInput, h RemoteHost) []ControlRow {
	sc := controlHostScratchPool.Get().(*controlHostScratch)
	defer func() {
		clear(sc.wsIdx)
		clear(sc.liveIdx)
		clear(sc.owned)
		sc.owned = sc.owned[:0]
		sc.keySpans = sc.keySpans[:0]
		controlHostScratchPool.Put(sc)
	}()

	hasMissionsOrBots := len(in.Missions) > 0 || len(in.Bots) > 0
	key := func(kind, id string) string {
		if h.ID != "" {
			id = RemoteHostKey(h.ID, id)
		}
		return kind + ":" + id
	}
	wsIdx := sc.wsIdx
	var children map[string][]string
	for i := range h.Workspaces {
		w := &h.Workspaces[i]
		if !w.Archived {
			wsIdx[w.ID] = i
			if hasMissionsOrBots && w.ParentWorkspaceID != "" {
				if children == nil {
					children = make(map[string][]string)
				}
				children[w.ParentWorkspaceID] = append(children[w.ParentWorkspaceID], w.ID)
			}
		}
	}
	hasParentSession := false
	for i := range h.Sessions {
		if !h.Sessions[i].Archived && h.Sessions[i].ParentSessionID != "" {
			hasParentSession = true
			break
		}
	}
	liveIdx := sc.liveIdx
	if hasMissionsOrBots || hasParentSession {
		for i := range h.Sessions {
			if !h.Sessions[i].Archived {
				liveIdx[h.Sessions[i].ID] = i
			}
		}
	}

	var staffByID map[string]protocol.StudioEmployee
	if len(in.Staff) > 0 && hasMissionsOrBots {
		staffByID = make(map[string]protocol.StudioEmployee, len(in.Staff))
		for _, p := range in.Staff {
			if _, ok := staffByID[p.ID]; !ok {
				staffByID[p.ID] = p
			}
		}
	}
	// Each row gets an integer slot: [0 .. nSpecial-1] for missions/bots, [nSpecial + i] for h.Workspaces[i].
	var takenSlot, seatedSlot map[string]int
	var claim func(ws string, slot int)
	var specialRows []ControlRow
	if hasMissionsOrBots {
		takenSlot = make(map[string]int)
		seatedSlot = make(map[string]int)
		claim = func(ws string, slot int) {
			if _, ok := takenSlot[ws]; ws == "" || ok {
				return
			}
			takenSlot[ws] = slot
			for _, child := range children[ws] {
				claim(child, slot)
			}
		}
		for _, it := range controlMissions(in.Missions) {
			var ws protocol.Workspace
			if wi, ok := wsIdx[it.WorkspaceID]; ok {
				ws = h.Workspaces[wi]
			}
			var lead protocol.StudioEmployee
			if id := it.StudioEmployeeID(0); id != "" {
				if emp, ok := staffByID[id]; ok {
					lead = emp
				} else {
					lead = missionLead(it, nil)
				}
			} else {
				lead = missionLead(it, nil)
			}
			row := ControlRow{Key: key("mission", it.ID), Owner: ControlMission, Mission: it, Workspace: ws, Staff: lead}
			if closed := it.Status == protocol.BotItemClosed; closed && (row.Workspace.ID == "" || takenSlot[it.WorkspaceID] > 0) {
				continue // its workspace is gone, or later work took it over
			}
			slot := len(specialRows) + 1 // 1-based in takenSlot/seatedSlot so 0 means unclaimed
			claim(it.WorkspaceID, slot)
			m := it.Studio
			seats := []string{it.SessionID, m.ActiveID}
			for _, hire := range m.Hires {
				seats = append(seats, hire.SessionID)
			}
			for _, task := range m.Tasks {
				seats = append(seats, task.SessionID)
				claim(task.WorkspaceID, slot)
			}
			for _, id := range seats {
				if _, ok := seatedSlot[id]; id != "" && !ok {
					seatedSlot[id] = slot
				}
			}
			specialRows = append(specialRows, row)
		}
		chats := botChats(in.Bots, h.Sessions, wsIdx)
		for _, b := range in.Bots {
			ai, ok := liveIdx[b.HomeSessionID]
			if !ok && len(chats[b.ID]) > 0 {
				ai, ok = chats[b.ID][0], true
			}
			if !ok {
				continue
			}
			a := &h.Sessions[ai]
			if seatedSlot[a.ID] > 0 || takenSlot[a.WorkspaceID] > 0 {
				continue
			}
			var ws protocol.Workspace
			if wi, ok := wsIdx[a.WorkspaceID]; ok {
				ws = h.Workspaces[wi]
			}
			row := ControlRow{Key: key("bot", b.ID), Owner: ControlBot, Bot: b, Workspace: ws, Staff: staffByID[b.ID]}
			slot := len(specialRows) + 1
			claim(a.WorkspaceID, slot)
			seatedSlot[a.ID] = slot
			for _, ci := range chats[b.ID] {
				if id := h.Sessions[ci].ID; seatedSlot[id] == 0 {
					seatedSlot[id] = slot
				}
			}
			specialRows = append(specialRows, row)
		}
	}

	// Partition one pooled []int scratch buffer into topIdx, nextSession, rowHead, rowTail, ownedCounts.
	nSess := len(h.Sessions)
	nSpecial := len(specialRows)
	nSlots := nSpecial + len(h.Workspaces)
	needInts := 2*nSess + 3*nSlots
	if cap(sc.intBuf) < needInts {
		sc.intBuf = make([]int, needInts)
	} else {
		sc.intBuf = sc.intBuf[:needInts]
	}
	topIdx := sc.intBuf[0:nSess]
	nextSession := sc.intBuf[nSess : 2*nSess]
	rowHead := sc.intBuf[2*nSess : 2*nSess+nSlots]
	rowTail := sc.intBuf[2*nSess+nSlots : 2*nSess+2*nSlots]
	ownedCounts := sc.intBuf[2*nSess+2*nSlots : needInts]
	for i := range rowHead {
		rowHead[i] = -1
		rowTail[i] = -1
		ownedCounts[i] = 0
	}

	// Precompute top-level session index for each live session once, using stack-allocated cycle detection.
	for i := range h.Sessions {
		if h.Sessions[i].Archived {
			topIdx[i] = -1
			continue
		}
		if h.Sessions[i].ParentSessionID == "" {
			topIdx[i] = i
			continue
		}
		cur := i
		var visited [8]int
		visited[0] = i
		nVis := 1
		var overflow map[int]struct{}
		for {
			pid := h.Sessions[cur].ParentSessionID
			if pid == "" {
				break
			}
			pIdx, ok := liveIdx[pid]
			if !ok {
				break
			}
			seen := false
			if overflow != nil {
				_, seen = overflow[pIdx]
				if !seen {
					overflow[pIdx] = struct{}{}
				}
			} else {
				for j := 0; j < nVis; j++ {
					if visited[j] == pIdx {
						seen = true
						break
					}
				}
				if !seen {
					if nVis < len(visited) {
						visited[nVis] = pIdx
						nVis++
					} else {
						overflow = make(map[int]struct{}, 16)
						for j := 0; j < nVis; j++ {
							overflow[visited[j]] = struct{}{}
						}
						overflow[pIdx] = struct{}{}
					}
				}
			}
			if seen {
				break
			}
			cur = pIdx
		}
		topIdx[i] = cur
	}

	// Build flat integer-indexed linked list of session indices per row slot.
	for i := range h.Sessions {
		nextSession[i] = -1
		a := &h.Sessions[i]
		if a.Archived {
			continue
		}
		t := &h.Sessions[topIdx[i]]
		slot := -1
		if hasMissionsOrBots {
			if s1 := seatedSlot[a.ID]; s1 > 0 {
				slot = s1 - 1
			} else if s2 := seatedSlot[t.ID]; s2 > 0 {
				slot = s2 - 1
			} else if s3 := takenSlot[a.WorkspaceID]; s3 > 0 {
				slot = s3 - 1
			} else if s4 := takenSlot[t.WorkspaceID]; s4 > 0 {
				slot = s4 - 1
			}
		}
		if slot < 0 {
			wi, ok := wsIdx[t.WorkspaceID]
			if !ok {
				continue
			}
			slot = nSpecial + wi
		}
		if prev := rowTail[slot]; prev >= 0 {
			nextSession[prev] = i
		} else {
			rowHead[slot] = i
		}
		rowTail[slot] = i
	}

	// Build direct workspace ownership per slot in one flat string slab (avoiding 200+ 1-element slice allocs).
	for i := range h.Workspaces {
		w := &h.Workspaces[i]
		slot := nSpecial + i
		if hasMissionsOrBots {
			if s := takenSlot[w.ID]; s > 0 {
				slot = s - 1
			}
		}
		ownedCounts[slot]++
	}
	ownedSlab := make([]string, len(h.Workspaces))
	if cap(sc.owned) < nSlots {
		sc.owned = make([][]string, nSlots)
	} else {
		sc.owned = sc.owned[:nSlots]
	}
	owned := sc.owned
	off := 0
	for s, cnt := range ownedCounts {
		if cnt > 0 {
			owned[s] = ownedSlab[off : off : off+cnt]
			off += cnt
		} else {
			owned[s] = nil
		}
	}
	for i := range h.Workspaces {
		w := &h.Workspaces[i]
		slot := nSpecial + i
		if hasMissionsOrBots {
			if s := takenSlot[w.ID]; s > 0 {
				slot = s - 1
			}
		}
		owned[slot] = append(owned[slot], w.ID)
	}
	// A worktree whose sessions all answer to one elsewhere is part of that one's row.
	for slot, head := range rowHead {
		for ai := head; ai >= 0; ai = nextSession[ai] {
			wsID := h.Sessions[ai].WorkspaceID
			if hasMissionsOrBots && takenSlot[wsID] > 0 {
				continue
			}
			if wi, ok := wsIdx[wsID]; ok {
				if rowHead[nSpecial+wi] >= 0 {
					continue
				}
			}
			if !slices.Contains(owned[slot], wsID) {
				owned[slot] = append(owned[slot], wsID)
			}
		}
	}

	// Count surviving rows, total requests, and total key bytes up front so out, reqSlab, and keySlab are each allocated once.
	wsRows := 0
	totalReqs := 0
	totalKeyBytes := 0
	remotePrefixLen := 0
	if h.ID != "" {
		remotePrefixLen = len(h.ID) + 1
	}
	for slot := range specialRows {
		for ai := rowHead[slot]; ai >= 0; ai = nextSession[ai] {
			a := &h.Sessions[ai]
			for pi := range a.PendingPermissions {
				totalReqs++
				totalKeyBytes += remotePrefixLen + len("permission:") + len(a.PendingPermissions[pi].ID)
			}
			for qi := range a.PendingQuestions {
				totalReqs++
				totalKeyBytes += remotePrefixLen + len("question:") + len(a.PendingQuestions[qi].ID)
			}
		}
		if specialRows[slot].Owner == ControlMission && specialRows[slot].Mission.Status == protocol.BotItemNeedsYou && specialRows[slot].Mission.Studio.Phase == "review" {
			totalReqs++
		}
	}
	for i := range h.Workspaces {
		w := &h.Workspaces[i]
		if w.Archived || (hasMissionsOrBots && takenSlot[w.ID] > 0) || in.Completed[w.ID] {
			continue
		}
		head := rowHead[nSpecial+i]
		if head < 0 {
			continue
		}
		wsRows++
		totalKeyBytes += len("workspace:") + remotePrefixLen + len(w.ID)
		for ai := head; ai >= 0; ai = nextSession[ai] {
			a := &h.Sessions[ai]
			for pi := range a.PendingPermissions {
				totalReqs++
				totalKeyBytes += remotePrefixLen + len("permission:") + len(a.PendingPermissions[pi].ID)
			}
			for qi := range a.PendingQuestions {
				totalReqs++
				totalKeyBytes += remotePrefixLen + len("question:") + len(a.PendingQuestions[qi].ID)
			}
		}
	}

	// Build all workspace row keys and request keys into one flat string slab.
	var keyB strings.Builder
	if totalKeyBytes > 0 {
		keyB.Grow(totalKeyBytes)
	}
	keySpans := sc.keySpans[:0]
	addKey := func(kind, id string) {
		start := keyB.Len()
		if h.ID != "" {
			if kind == "workspace" {
				keyB.WriteString("workspace:")
				keyB.WriteString(h.ID)
				keyB.WriteByte(':')
				keyB.WriteString(id)
			} else {
				keyB.WriteString(h.ID)
				keyB.WriteByte(':')
				keyB.WriteString(kind)
				keyB.WriteByte(':')
				keyB.WriteString(id)
			}
		} else {
			keyB.WriteString(kind)
			keyB.WriteByte(':')
			keyB.WriteString(id)
		}
		keySpans = append(keySpans, start, keyB.Len())
	}
	for slot := range specialRows {
		for ai := rowHead[slot]; ai >= 0; ai = nextSession[ai] {
			a := &h.Sessions[ai]
			for pi := range a.PendingPermissions {
				addKey("permission", a.PendingPermissions[pi].ID)
			}
			for qi := range a.PendingQuestions {
				addKey("question", a.PendingQuestions[qi].ID)
			}
		}
	}
	for i := range h.Workspaces {
		w := &h.Workspaces[i]
		if w.Archived || (hasMissionsOrBots && takenSlot[w.ID] > 0) || in.Completed[w.ID] {
			continue
		}
		head := rowHead[nSpecial+i]
		if head < 0 {
			continue
		}
		addKey("workspace", w.ID)
		for ai := head; ai >= 0; ai = nextSession[ai] {
			a := &h.Sessions[ai]
			for pi := range a.PendingPermissions {
				addKey("permission", a.PendingPermissions[pi].ID)
			}
			for qi := range a.PendingQuestions {
				addKey("question", a.PendingQuestions[qi].ID)
			}
		}
	}
	sc.keySpans = keySpans
	keySlab := keyB.String()
	spanPos := 0
	nextKey := func() string {
		s := keySlab[keySpans[spanPos]:keySpans[spanPos+1]]
		spanPos += 2
		return s
	}

	var reqSlab []ControlRequest
	if totalReqs > 0 {
		reqSlab = make([]ControlRequest, 0, totalReqs)
	}
	out := make([]ControlRow, 0, nSpecial+wsRows)
	offline := h.Status == RemoteOffline
	for slot := range specialRows {
		out = out[:len(out)+1]
		r := &out[len(out)-1]
		*r = specialRows[slot]
		r.workspaces = owned[slot]
		r.HostID, r.Offline = h.ID, offline
		var ok bool
		reqSlab, ok = r.settleIndexed(in, h, rowHead[slot], nextSession, topIdx, reqSlab, nextKey)
		if !ok {
			out = out[:len(out)-1]
		}
	}
	for i := range h.Workspaces {
		w := &h.Workspaces[i]
		if w.Archived || (hasMissionsOrBots && takenSlot[w.ID] > 0) || in.Completed[w.ID] {
			continue
		}
		slot := nSpecial + i
		head := rowHead[slot]
		if head < 0 {
			continue
		}
		out = out[:len(out)+1]
		r := &out[len(out)-1]
		*r = ControlRow{
			Key:        nextKey(),
			Workspace:  *w,
			HostID:     h.ID,
			Offline:    offline,
			workspaces: owned[slot],
		}
		var ok bool
		reqSlab, ok = r.settleIndexed(in, h, head, nextSession, topIdx, reqSlab, nextKey)
		if !ok {
			out = out[:len(out)-1]
		}
	}
	return out
}

// settleIndexed works out what row r is doing from its sessions (linked via head/nextSession) and its mission, and reports whether it belongs in the list.
func (r *ControlRow) settleIndexed(in ControlInput, h RemoteHost, head int, nextSession, topIdx []int, reqSlab []ControlRequest, nextKey func() string) ([]ControlRequest, bool) {
	open := r.Owner == ControlMission && r.Mission.Status != protocol.BotItemClosed
	if !open && in.Completed[r.Workspace.ID] {
		// Advance nextKey past any requests belonging to skipped special rows so slab offsets stay aligned.
		for ai := head; ai >= 0; ai = nextSession[ai] {
			a := &h.Sessions[ai]
			for range a.PendingPermissions {
				nextKey()
			}
			for range a.PendingQuestions {
				nextKey()
			}
		}
		return reqSlab, false
	}
	r.Kind = AttentionIdle
	if r.Owner == ControlMission {
		r.At = in.Clock.mission(r.Mission)
	}
	carrierIdx := -1
	activeIdx := -1
	activeID := ""
	if open {
		activeID = r.Mission.Studio.ActiveID
	}
	reqStart := len(reqSlab)
	for ai := head; ai >= 0; ai = nextSession[ai] {
		a := &h.Sessions[ai]
		if activeID != "" && activeIdx < 0 && a.ID == activeID {
			activeIdx = ai
		}
		at := in.Clock.sessionPtr(h.ID, a)
		k := sessionAttentionPtr(a)
		if live := h.Status == RemoteOnline && (h.ID != "" || !in.Kept); live && k <= AttentionQuestion && len(a.PendingPermissions)+len(a.PendingQuestions) == 0 {
			// The mark is left over from a request that is gone, see protocol.SessionHookState.
			if k = AttentionIdle; sessionWorkingPtr(a) {
				k = AttentionWorking
			}
		}
		if r.Owner == ControlMission && k > AttentionQuestion {
			// The mission says how its own work goes. Once it is closed its sessions count again, from what they do after that.
			if open || !at.After(r.Mission.UpdatedAt) {
				k = AttentionIdle
			}
		}
		if topIdx[ai] == ai || k <= AttentionQuestion {
			if at.After(r.At) {
				r.At = at
			}
		}
		if k < r.Kind || carrierIdx < 0 || (k == r.Kind && a.UpdatedAt.After(h.Sessions[carrierIdx].UpdatedAt)) {
			r.Kind, carrierIdx = k, ai
		}
		r.Queued += len(a.QueuedMessages)
		for i := range a.PendingPermissions {
			p := &a.PendingPermissions[i]
			rk := nextKey()
			reqSlab = append(reqSlab, ControlRequest{
				Key:   rk,
				Row:   r.Key,
				Kind:  ControlPermission,
				Since: p.CreatedAt,
				Card: SlotCard{
					Origin:     in.Origin,
					HostID:     h.ID,
					ServerID:   h.ServerID,
					Key:        rk,
					Kind:       SlotPermission,
					Session:    *a,
					Permission: *p,
					Since:      p.CreatedAt,
				},
			})
		}
		for i := range a.PendingQuestions {
			q := &a.PendingQuestions[i]
			kind := ControlQuestion
			if q.Kind == QuestionKindPlan {
				kind = ControlPlan
			}
			rk := nextKey()
			reqSlab = append(reqSlab, ControlRequest{
				Key:   rk,
				Row:   r.Key,
				Kind:  kind,
				Since: q.CreatedAt,
				Card: SlotCard{
					Origin:   in.Origin,
					HostID:   h.ID,
					ServerID: h.ServerID,
					Key:      rk,
					Kind:     SlotQuestion,
					Session:  *a,
					Question: *q,
					Since:    q.CreatedAt,
				},
			})
		}
	}
	if carrierIdx >= 0 {
		r.Session = h.Sessions[topIdx[carrierIdx]]
	}
	if open && r.Kind > AttentionQuestion && activeIdx >= 0 {
		// The seat whose turn it is speaks for the mission.
		r.Session = h.Sessions[activeIdx]
	}
	if open && r.Kind > AttentionQuestion {
		phase := r.Mission.Studio.Phase
		switch {
		case phase == "stopped" || phase == "queue-error":
			r.Kind = AttentionFailed
		case r.Mission.Status == protocol.BotItemNeedsYou:
			r.Kind = AttentionPermission
			if phase == "review" {
				reqSlab = append(reqSlab, ControlRequest{Key: "mission:" + r.Mission.ID, Row: r.Key, Kind: ControlAccept, Mission: r.Mission, Since: r.At})
			}
		case r.Mission.Status == protocol.BotItemInProgress:
			r.Kind = AttentionWorking
		}
	}
	if len(reqSlab) > reqStart {
		r.Requests = reqSlab[reqStart:len(reqSlab):len(reqSlab)]
		if len(r.Requests) > 1 {
			slices.SortStableFunc(r.Requests, func(a, b ControlRequest) int { return a.Since.Compare(b.Since) })
		}
	}
	r.Status = r.taskStatus(open)
	if r.Workspace.IsSnoozed(in.Now) {
		r.Kind = AttentionSnoozed
	}
	return reqSlab, true
}

// taskStatus is the status of a row whose Kind and Session are settled, open for a mission that is not closed. The kind decides where it says something, so that a row's status and its badge never differ. A row that is settled and read has the status of the session it shows, except HookStateWaitingInput (no open question, permission, or reported need) counts as done so Activity counts match control needs-input.
func (r *ControlRow) taskStatus(open bool) string {
	switch r.Kind {
	case AttentionPermission, AttentionQuestion:
		if r.Offline {
			return StatusBlocked
		}
		return protocol.TaskNeedsInput
	case AttentionFailed:
		return protocol.TaskFailed
	case AttentionWorking, AttentionUsageLimited:
		// A turn that a usage limit stopped goes on by itself.
		return protocol.TaskRunning
	}
	switch {
	case open:
		// A mission that waits for its turn starts by itself.
		return protocol.TaskRunning
	case r.Owner == ControlMission && r.Kind == AttentionIdle:
		return protocol.TaskDone
	}
	state := protocol.SessionHookState(r.Session)
	switch state {
	case protocol.HookStateWaitingInput:
		return protocol.TaskDone
	case protocol.HookStateBlocked:
		return StatusBlocked
	}
	return protocol.TaskStatusOf(state)
}

// controlMissions are the missions that own a row, the latest first: a retry stands for the attempt it replaces, and one called off stands for nothing.
func controlMissions(items []protocol.BotItem) []protocol.BotItem {
	if len(items) == 0 {
		return nil
	}
	var replaced map[string]struct{}
	for i := range items {
		st := items[i].Studio
		if st != nil && st.Previous != "" && st.QueuedAt == nil {
			if replaced == nil {
				replaced = make(map[string]struct{}, 8)
			}
			replaced[st.Previous] = struct{}{}
		}
	}
	type missionOrderKey struct {
		idx    int
		closed bool
		sec    int64
		nsec   int32
	}
	var stackBuf [128]missionOrderKey
	keys := stackBuf[:0]
	if len(items) > len(stackBuf) {
		keys = make([]missionOrderKey, 0, len(items))
	}
	for i := range items {
		it := &items[i]
		st := it.Studio
		if st == nil || st.Phase == "cancelled" {
			continue
		}
		if replaced != nil && (it.Status == protocol.BotItemClosed || st.Phase == "stopped" || st.Phase == "returned") {
			if _, ok := replaced[it.ID]; ok {
				continue
			}
		}
		t := it.CreatedAt
		keys = append(keys, missionOrderKey{
			idx:    i,
			closed: it.Status == protocol.BotItemClosed,
			sec:    t.Unix(),
			nsec:   int32(t.Nanosecond()),
		})
	}
	if len(keys) == 0 {
		return nil
	}
	if len(keys) > 1 {
		slices.SortStableFunc(keys, func(a, b missionOrderKey) int {
			// Work that goes on keeps its workspace from what was accepted there before.
			if a.closed != b.closed {
				if a.closed {
					return 1
				}
				return -1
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
	}
	out := make([]protocol.BotItem, len(keys))
	for i, k := range keys {
		out[i] = items[k.idx]
	}
	return out
}

// missionLead is who leads mission it, with the look the office gives a lead it keeps no record of.
func missionLead(it protocol.BotItem, staff []protocol.StudioEmployee) protocol.StudioEmployee {
	if id := it.StudioEmployeeID(0); id != "" {
		for i := range staff {
			if staff[i].ID == id {
				return staff[i]
			}
		}
	}
	m := it.Studio
	return protocol.StudioEmployee{ID: it.BotID, Name: m.Lead, Room: m.Room, Level: m.Level, Provider: m.Provider, Model: m.Model, Look: protocol.DefaultStudioLeadLook(m.Room, m.Lead)}
}

// MissionOfSession is the mission session id works on, the latest of several, and who of staff the session is there. It is false for a session of no mission.
func MissionOfSession(missions []protocol.BotItem, id string, staff []protocol.StudioEmployee) (protocol.BotItem, protocol.StudioEmployee, bool) {
	if id == "" || len(missions) == 0 {
		return protocol.BotItem{}, protocol.StudioEmployee{}, false
	}
	foundIdx := -1
	who := ""
	for i := range missions {
		it := &missions[i]
		m := it.Studio
		if m == nil || (foundIdx >= 0 && !it.UpdatedAt.After(missions[foundIdx].UpdatedAt)) {
			continue
		}
		matchedWho := ""
		matched := false
		for ti := range m.Tasks {
			t := &m.Tasks[ti]
			if t.SessionID == id && t.EmployeeID != "" {
				matchedWho = t.EmployeeID
				matched = true
				break
			}
		}
		if !matched {
			for hi := range m.Hires {
				if m.Hires[hi].SessionID == id {
					matchedWho = it.StudioEmployeeID(hi + 1)
					matched = true
					break
				}
			}
		}
		if !matched && it.SessionID == id {
			matchedWho = it.BotID
			matched = true
		}
		if !matched {
			continue
		}
		foundIdx = i
		who = matchedWho
	}
	if foundIdx < 0 {
		return protocol.BotItem{}, protocol.StudioEmployee{}, false
	}
	found := missions[foundIdx]
	for i := range staff {
		if staff[i].ID == who {
			return found, staff[i], true
		}
	}
	if who == found.BotID {
		return found, missionLead(found, staff), true
	}
	return found, protocol.StudioEmployee{}, false
}

// ControlFilter is a chip over the list.
type ControlFilter string

const (
	ControlActive   ControlFilter = "active"
	ControlAll      ControlFilter = ""
	ControlWaiting  ControlFilter = "waiting"
	ControlBlocked  ControlFilter = "blocked"
	ControlRunning  ControlFilter = "running"
	ControlDone     ControlFilter = "done"
	ControlFailed   ControlFilter = "failed"
	ControlArchived ControlFilter = "archived"
	ControlSnoozed  ControlFilter = "snoozed"
)

// ControlStatuses lists the filters by status in the order they show. Every row under ControlAll is under exactly one of them, so their counts add up to its count.
var ControlStatuses = []ControlFilter{ControlWaiting, ControlBlocked, ControlRunning, ControlFailed, ControlDone, ControlArchived}

// ControlStatus is the filter that shows the rows with status, one of the protocol.Task constants or StatusBlocked.
func ControlStatus(status string) ControlFilter {
	switch status {
	case protocol.TaskNeedsInput:
		return ControlWaiting
	case StatusBlocked:
		return ControlBlocked
	case protocol.TaskDone:
		return ControlDone
	case protocol.TaskFailed:
		return ControlFailed
	case protocol.TaskArchived:
		return ControlArchived
	}
	return ControlRunning
}

// In reports whether row r shows under filter f. A snoozed row was put away for now and shows only under ControlSnoozed. ControlActive covers rows that are running, need input or are blocked.
func (r ControlRow) In(f ControlFilter) bool {
	if r.Kind == AttentionSnoozed {
		return f == ControlSnoozed
	}
	if f == ControlActive {
		s := ControlStatus(r.Status)
		return s == ControlRunning || s == ControlWaiting || s == ControlBlocked
	}
	return f == ControlAll || f == ControlStatus(r.Status)
}

// CountControl is how many rows show under each filter.
func CountControl(rows []ControlRow) map[ControlFilter]int {
	out := make(map[ControlFilter]int, len(ControlStatuses)+3)
	for i := range rows {
		if rows[i].Kind == AttentionSnoozed {
			out[ControlSnoozed]++
			continue
		}
		out[ControlAll]++
		out[ControlStatus(rows[i].Status)]++
	}
	out[ControlActive] = out[ControlRunning] + out[ControlWaiting] + out[ControlBlocked]
	return out
}

// ControlDeck is the queue of decisions: the oldest request of each row that is not snoozed and whose host answers, the oldest first. The next request of a row follows once this one is answered, so the deck is as long as the rows that wait.
func ControlDeck(rows []ControlRow) []ControlRequest {
	type deckOrderKey struct {
		rowIdx int
		sec    int64
		nsec   int32
	}
	var stackIdx [256]deckOrderKey
	indices := stackIdx[:0]
	for i := range rows {
		r := &rows[i]
		if len(r.Requests) > 0 && !r.Offline && r.Kind != AttentionSnoozed {
			since := r.Requests[0].Since
			indices = append(indices, deckOrderKey{rowIdx: i, sec: since.Unix(), nsec: int32(since.Nanosecond())})
		}
	}
	if len(indices) == 0 {
		return nil
	}
	if len(indices) > 1 {
		slices.SortStableFunc(indices, func(a, b deckOrderKey) int {
			if a.sec != b.sec {
				if a.sec < b.sec {
					return -1
				}
				return 1
			}
			if a.nsec != b.nsec {
				if a.nsec < b.nsec {
					return -1
				}
				return 1
			}
			return cmp.Compare(rows[a.rowIdx].Requests[0].Key, rows[b.rowIdx].Requests[0].Key)
		})
	}
	out := make([]ControlRequest, len(indices))
	for i, k := range indices {
		out[i] = rows[k.rowIdx].Requests[0]
	}
	return out
}

// ControlThreads are the rows under filter f as they show below deck: those that wait without a card there or are blocked first, the longest waiting first, then the pinned ones, then the others, each by their last turn event. A row whose request is a card is not repeated.
func ControlThreads(rows []ControlRow, f ControlFilter, deck []ControlRequest) []ControlRow {
	var carded map[string]struct{}
	if len(deck) > 0 {
		carded = controlCardedPool.Get().(map[string]struct{})
		defer func() {
			clear(carded)
			controlCardedPool.Put(carded)
		}()
		for i := range deck {
			carded[deck[i].Row] = struct{}{}
		}
	}
	// Partition directly into the 3 rank buckets (0=waiting, 1=pinned, 2=other) without sorting ~1.8 KB structs across buckets.
	type waitKey struct {
		idx  int
		sec  int64
		nsec int32
	}
	var waitBuf [64]waitKey
	waitKeys := waitBuf[:0]
	var n1, n2 int
	for i := range rows {
		r := &rows[i]
		if !r.In(f) {
			continue
		}
		if _, ok := carded[r.Key]; ok {
			continue
		}
		switch {
		case r.NeedsSomebody():
			t := r.At
			waitKeys = append(waitKeys, waitKey{idx: i, sec: t.Unix(), nsec: int32(t.Nanosecond())})
		case r.Workspace.Pinned:
			n1++
		default:
			n2++
		}
	}
	n0 := len(waitKeys)
	total := n0 + n1 + n2
	if total == 0 {
		return nil
	}
	if n0 > 1 {
		slices.SortStableFunc(waitKeys, func(a, b waitKey) int {
			if a.sec != b.sec {
				if a.sec < b.sec {
					return -1
				}
				return 1
			}
			if a.nsec != b.nsec {
				if a.nsec < b.nsec {
					return -1
				}
				return 1
			}
			return 0
		})
	}
	out := make([]ControlRow, total)
	for i, k := range waitKeys {
		out[i] = rows[k.idx]
	}
	if n1 > 0 || n2 > 0 {
		p1, p2 := n0, n0+n1
		for i := range rows {
			r := &rows[i]
			if !r.In(f) {
				continue
			}
			if _, ok := carded[r.Key]; ok {
				continue
			}
			if r.NeedsSomebody() {
				continue
			}
			if r.Workspace.Pinned {
				out[p1] = *r
				p1++
			} else {
				out[p2] = *r
				p2++
			}
		}
	}
	return out
}

// HoldControl keeps next in the order prev had while the list is scrolled or touched: rows that left go, and new ones wait at the end.
func HoldControl(prev, next []ControlRow) []ControlRow {
	if len(next) <= 1 || len(prev) == 0 {
		return slices.Clone(next)
	}
	at := make(map[string]int, len(prev))
	for i := range prev {
		at[prev[i].Key] = i
	}
	type rankEntry struct {
		idx  int
		rank int
	}
	var stackBuf [256]rankEntry
	var order []rankEntry
	if len(next) <= len(stackBuf) {
		order = stackBuf[:len(next)]
	} else {
		order = make([]rankEntry, len(next))
	}
	fallback := len(prev)
	for i := range next {
		rank, ok := at[next[i].Key]
		if !ok {
			rank = fallback
		}
		order[i] = rankEntry{idx: i, rank: rank}
	}
	slices.SortStableFunc(order, func(a, b rankEntry) int { return cmp.Compare(a.rank, b.rank) })
	out := make([]ControlRow, len(next))
	for i, e := range order {
		out[i] = next[e.idx]
	}
	return out
}
