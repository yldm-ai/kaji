package company

import (
	"cmp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/state"

	"github.com/yldm-ai/kaji/packages/protocol"
)

type ControlStatus string

const (
	CtrlWorking     ControlStatus = "working"
	CtrlThinking    ControlStatus = "thinking"
	CtrlAttention   ControlStatus = "attention"
	CtrlError       ControlStatus = "error"
	CtrlCelebrating ControlStatus = "celebrating"
	CtrlIdle        ControlStatus = "idle"
)

const celebrationWindow = 3 * time.Minute

// ControlEmployee unifies Studio permanent staff, active Studio missions, resting bots, and standalone running sessions.
type ControlEmployee struct {
	ID            string
	HostID        string
	HostName      string
	EmployeeID    string
	BotID         string
	SessionID     string
	MissionID     string
	Name          string
	Role          string
	Level         int
	Room          string
	Seat          int
	Status        ControlStatus
	TaskLabel     string
	WaitReason    string
	Standalone    bool
	OffDuty       bool
	HasMission    bool
	MissionPhase  string
	MissionStatus protocol.BotItemStatus
	MissionCheck  string
	Permissions   []protocol.SessionPermissionRequest
	Questions     []protocol.SessionQuestionRequest
	StaffRecord   *protocol.StudioEmployee
	// SpokenFor marks one whose order waits on the row of a teammate (speakForOrders).
	SpokenFor bool
}

func controlStatusRank(st ControlStatus) int {
	switch st {
	case CtrlError:
		return 0
	case CtrlAttention:
		return 1
	case CtrlWorking:
		return 2
	case CtrlThinking:
		return 3
	case CtrlCelebrating:
		return 4
	default:
		return 5
	}
}

func classifySessionStatus(ag *protocol.SessionSnapshot) (ControlStatus, string) {
	if ag == nil {
		return CtrlIdle, ""
	}
	if len(ag.PendingPermissions) > 0 {
		p := ag.PendingPermissions[0]
		detail := NonEmptyStr(protocol.ToolLabel(p.Title), p.Command, protocol.ToolLabel(p.ToolName))
		return CtrlAttention, detail
	}
	if len(ag.PendingQuestions) > 0 {
		q := ag.PendingQuestions[0]
		detail := q.Title
		if detail == "" && len(q.Questions) > 0 {
			detail = q.Questions[0].Question
		}
		return CtrlAttention, detail
	}
	// The rest goes by the state of the control digest, so the room and the digest count alike.
	switch protocol.SessionHookState(*ag) {
	case protocol.HookStateNeedsInput, protocol.HookStateBlocked:
		if ag.Progress.NeedsSince() != nil {
			return CtrlAttention, NonEmptyStr(ag.Progress.Needs[0].Text, ag.AttentionReason)
		}
		return CtrlAttention, ag.AttentionReason
	case protocol.HookStateRunning:
		if ag.Status == protocol.SessionStatusInitializing {
			return CtrlThinking, ""
		}
		return CtrlWorking, ""
	case protocol.HookStateFailed:
		return CtrlError, ag.LastError
	case protocol.HookStateWaitingReset:
		// It goes on by itself, so nobody has to look at it.
		return CtrlIdle, ""
	}
	if ag.LastError != "" {
		return CtrlError, ag.LastError
	}
	if ag.AttentionRequired {
		return CtrlAttention, ag.AttentionReason
	}
	return CtrlIdle, ""
}

func ClassifyMissionSeatStatus(it *protocol.BotItem, seat int, empID string, ag *protocol.SessionSnapshot, now time.Time) (ControlStatus, string) {
	if ag != nil {
		st, reason := classifySessionStatus(ag)
		if st == CtrlAttention || st == CtrlError || st == CtrlWorking || st == CtrlThinking {
			return st, reason
		}
	}
	if it == nil || it.Studio == nil {
		return CtrlIdle, ""
	}
	m := it.Studio
	if it.Status == protocol.BotItemClosed {
		if m.Phase == "review" && !it.UpdatedAt.IsZero() && now.Sub(it.UpdatedAt) <= celebrationWindow {
			return CtrlCelebrating, ""
		}
		return CtrlIdle, ""
	}
	// Check task-level status for this employee first.
	for _, task := range m.Tasks {
		if (empID != "" && task.EmployeeID == empID) || (ag != nil && task.SessionID == ag.ID) {
			switch task.Status {
			case "blocked":
				return CtrlError, NonEmptyStr(task.Title, it.WaitReason)
			case "running":
				return CtrlWorking, ""
			case "integrated":
				if !it.UpdatedAt.IsZero() && now.Sub(it.UpdatedAt) <= celebrationWindow {
					return CtrlCelebrating, ""
				}
			}
		}
	}
	if m.Phase == "stopped" || m.Phase == "queue-error" {
		return CtrlError, it.WaitReason
	}
	if it.Status == protocol.BotItemNeedsYou || m.Phase == "review" {
		if seat == 0 || (ag != nil && ag.ID == m.ActiveID) {
			return CtrlAttention, it.WaitReason
		}
	}
	switch m.Phase {
	case "planning", "reviewing", "checking":
		if seat == 0 || (ag != nil && ag.ID == m.ActiveID) {
			return CtrlThinking, ""
		}
	case "building", "meeting":
		if seat == 0 || (ag != nil && ag.ID == m.ActiveID) {
			return CtrlWorking, ""
		}
	}
	return CtrlIdle, ""
}

type controlMissionLink struct {
	itemIdx int
	seat    int
	prio    int
}

type controlRosterScratch struct {
	replaced       map[string]struct{}
	bestMission    map[string]controlMissionLink
	sessionByID    map[string]int
	botByID        map[string]int
	claimedEmp     map[string]struct{}
	claimedBot     map[string]struct{}
	claimedSession map[string]struct{}
}

var controlRosterPool = sync.Pool{
	New: func() any {
		return &controlRosterScratch{
			replaced:       make(map[string]struct{}, 16),
			bestMission:    make(map[string]controlMissionLink, 128),
			sessionByID:    make(map[string]int, 128),
			botByID:        make(map[string]int, 32),
			claimedEmp:     make(map[string]struct{}, 128),
			claimedBot:     make(map[string]struct{}, 32),
			claimedSession: make(map[string]struct{}, 128),
		}
	},
}

// studioItemWinsTie reports whether items[aIdx] (at seat aSeat) beats items[bIdx] (at seat bSeat) under equal priority, matching OfficeItems order (CreatedAt DESC, ID DESC, index ASC) + UpdatedAt.After semantics.
func studioItemBeats(items []protocol.BotItem, aIdx, aSeat int, aPrio int, prev controlMissionLink) bool {
	if aPrio != prev.prio {
		return aPrio > prev.prio
	}
	a, b := &items[aIdx], &items[prev.itemIdx]
	if !a.UpdatedAt.Equal(b.UpdatedAt) {
		return a.UpdatedAt.After(b.UpdatedAt)
	}
	// When UpdatedAt is equal, the item that appears earlier in OfficeItems wins (CreatedAt DESC, ID DESC, index ASC, then earlier seat).
	if !a.CreatedAt.Equal(b.CreatedAt) {
		return a.CreatedAt.After(b.CreatedAt)
	}
	if a.ID != b.ID {
		return a.ID > b.ID
	}
	if aIdx != prev.itemIdx {
		return aIdx < prev.itemIdx
	}
	return aSeat < prev.seat
}

// BuildControlRoster unifies Studio permanent staff, active Studio missions, resting bots, and standalone sessions across all floors.
func BuildControlRoster(
	staff []protocol.StudioEmployee,
	items []protocol.BotItem,
	bots []protocol.Bot,
	sessions []protocol.SessionSnapshot,
	prefs OfficeFloors,
	activeFloors int,
	now time.Time,
) []ControlEmployee {
	if activeFloors < 1 {
		activeFloors = 1
	}
	if activeFloors > protocol.StudioFloors {
		activeFloors = protocol.StudioFloors
	}

	sc := controlRosterPool.Get().(*controlRosterScratch)
	defer func() {
		if len(sc.replaced) > 0 {
			clear(sc.replaced)
		}
		if len(sc.bestMission) > 0 {
			clear(sc.bestMission)
		}
		if len(sc.sessionByID) > 0 {
			clear(sc.sessionByID)
		}
		if len(sc.botByID) > 0 {
			clear(sc.botByID)
		}
		if len(sc.claimedEmp) > 0 {
			clear(sc.claimedEmp)
		}
		if len(sc.claimedBot) > 0 {
			clear(sc.claimedBot)
		}
		if len(sc.claimedSession) > 0 {
			clear(sc.claimedSession)
		}
		controlRosterPool.Put(sc)
	}()

	// Map each employee ID to their highest-priority Studio mission directly from items (avoiding OfficeItems copy + sort).
	studioList := items
	var bestMission map[string]controlMissionLink
	if len(items) > 0 {
		hasReplaced := false
		for i := range items {
			st := items[i].Studio
			if st != nil && st.Previous != "" && st.QueuedAt == nil {
				sc.replaced[st.Previous] = struct{}{}
				hasReplaced = true
			}
		}
		bestMission = sc.bestMission
		for i := range items {
			it := &items[i]
			if it.Studio == nil {
				continue
			}
			prio := OfficePriorityPtr(it)
			if prio < 0 {
				prio = 0
			} else if prio > 0 && hasReplaced && it.Studio.Phase == "stopped" {
				if _, rep := sc.replaced[it.ID]; rep {
					prio = 0
				}
			}
			for seat := 0; seat <= len(it.Studio.Hires); seat++ {
				if seat > 0 && it.Studio.Hires[seat-1].SessionID == "" && len(it.Studio.Tasks) == 0 {
					continue
				}
				empID := it.StudioEmployeeID(seat)
				if empID == "" {
					continue
				}
				prev, exists := bestMission[empID]
				if !exists || studioItemBeats(items, i, seat, prio, prev) {
					bestMission[empID] = controlMissionLink{itemIdx: i, seat: seat, prio: prio}
				}
			}
		}
		if len(bestMission) == 0 {
			bestMission = nil
		}
	}

	var sessionByID map[string]int
	if len(sessions) > 0 && (len(bestMission) > 0 || len(bots) > 0) {
		sessionByID = sc.sessionByID
		for i := range sessions {
			sessionByID[sessions[i].ID] = i
		}
	}
	var botByID map[string]int
	if len(bots) > 0 {
		botByID = sc.botByID
		for i := range bots {
			botByID[bots[i].ID] = i
		}
	}

	var claimedEmp map[string]struct{}
	if len(bestMission) > 0 || len(bots) > 0 {
		claimedEmp = sc.claimedEmp
	}
	var claimedBot map[string]struct{}
	if len(bots) > 0 {
		claimedBot = sc.claimedBot
	}
	var claimedSession map[string]struct{}
	markSessionClaimed := func(id string) {
		if claimedSession == nil {
			claimedSession = sc.claimedSession
		}
		claimedSession[id] = struct{}{}
	}

	resolveSession := func(empID, botID string, link *controlMissionLink) *protocol.SessionSnapshot {
		if len(sessionByID) == 0 {
			return nil
		}
		if link != nil && studioList[link.itemIdx].Studio != nil {
			it := &studioList[link.itemIdx]
			m := it.Studio
			// Prefer live task session for this employee.
			for ti := range m.Tasks {
				task := &m.Tasks[ti]
				if task.EmployeeID == empID && task.SessionID != "" {
					if si, ok := sessionByID[task.SessionID]; ok {
						return &sessions[si]
					}
				}
			}
			if link.seat == 0 && it.SessionID != "" {
				if si, ok := sessionByID[it.SessionID]; ok {
					return &sessions[si]
				}
			}
			if link.seat > 0 && link.seat <= len(m.Hires) && m.Hires[link.seat-1].SessionID != "" {
				if si, ok := sessionByID[m.Hires[link.seat-1].SessionID]; ok {
					return &sessions[si]
				}
			}
			if m.ActiveID != "" && (link.seat == 0 || m.ActiveID == it.SessionID) {
				if si, ok := sessionByID[m.ActiveID]; ok {
					return &sessions[si]
				}
			}
		}
		if botID != "" {
			if bi, ok := botByID[botID]; ok && bots[bi].HomeSessionID != "" {
				if si, ok := sessionByID[bots[bi].HomeSessionID]; ok {
					return &sessions[si]
				}
			}
		}
		return nil
	}

	capHint := len(staff) + len(bots) + len(bestMission)
	if len(bestMission) == 0 && len(bots) == 0 {
		capHint += len(sessions)
	}
	out := make([]ControlEmployee, 0, capHint)

	// 1. Permanent Studio staff across all active floors.
	for i := range staff {
		p := &staff[i]
		if p.ID == "" || p.Level >= activeFloors {
			continue
		}
		if claimedEmp != nil {
			claimedEmp[p.ID] = struct{}{}
		}
		botID := ""
		if botByID != nil {
			if _, isBot := botByID[p.ID]; isBot {
				botID = p.ID
				claimedBot[p.ID] = struct{}{}
			}
		}
		var linkPtr *controlMissionLink
		if bestMission != nil {
			if link, ok := bestMission[p.ID]; ok {
				linkPtr = &link
			}
		}
		ag := resolveSession(p.ID, botID, linkPtr)
		if ag != nil {
			markSessionClaimed(ag.ID)
		}
		var itPtr *protocol.BotItem
		seat := p.Seat
		room := p.Room
		level := max(0, min(p.Level, activeFloors-1))
		taskLabel := ""
		missionID := ""
		missionPhase := ""
		var missionStatus protocol.BotItemStatus
		missionCheck := ""
		if linkPtr != nil && studioList[linkPtr.itemIdx].Studio != nil {
			itPtr = &studioList[linkPtr.itemIdx]
			missionID = itPtr.ID
			missionPhase = itPtr.Studio.Phase
			missionStatus = itPtr.Status
			missionCheck = itPtr.Studio.Check
			taskLabel = itPtr.Title
			if itPtr.Status != protocol.BotItemClosed {
				if itPtr.Studio.Room != "" {
					room = itPtr.Studio.Room
				}
				level = max(0, min(prefs.LevelForPtr(itPtr), activeFloors-1))
			}
		}
		st, waitReason := ClassifyMissionSeatStatus(itPtr, seat, p.ID, ag, now)
		if p.OffDuty && st == CtrlIdle {
			taskLabel = ""
		}
		if taskLabel == "" && ag != nil {
			taskLabel = ag.Title
		}
		entry := ControlEmployee{
			ID:            p.ID,
			EmployeeID:    p.ID,
			BotID:         botID,
			MissionID:     missionID,
			Name:          NonEmptyStr(p.Name, p.ID),
			Role:          NonEmptyStr(p.Skill, p.Provider),
			Level:         level,
			Room:          NonEmptyStr(room, "product"),
			Seat:          seat,
			Status:        st,
			TaskLabel:     taskLabel,
			WaitReason:    waitReason,
			OffDuty:       p.OffDuty,
			HasMission:    itPtr != nil,
			MissionPhase:  missionPhase,
			MissionStatus: missionStatus,
			MissionCheck:  missionCheck,
			StaffRecord:   p,
		}
		if ag != nil {
			entry.SessionID = ag.ID
			entry.Permissions = ag.PendingPermissions
			entry.Questions = ag.PendingQuestions
		}
		out = append(out, entry)
	}

	// 2. Mission participants not yet in permanent staff (temporary hires or unrecorded leads).
	for empID, link := range bestMission {
		if _, done := claimedEmp[empID]; done || studioList[link.itemIdx].Studio == nil {
			continue
		}
		it := &studioList[link.itemIdx]
		m := it.Studio
		// Skip closed-mission temporary hires unless recently celebrating.
		if it.Status == protocol.BotItemClosed && (now.Sub(it.UpdatedAt) > celebrationWindow || m.Phase != "review") {
			continue
		}
		level := max(0, min(prefs.LevelForPtr(it), activeFloors-1))
		name := m.Lead
		role := m.Room
		botID := ""
		if link.seat == 0 {
			botID = it.BotID
			if botID != "" && claimedBot != nil {
				claimedBot[botID] = struct{}{}
			}
		} else if link.seat <= len(m.Hires) {
			h := m.Hires[link.seat-1]
			name = NonEmptyStr(h.Name, h.Role)
			role = NonEmptyStr(h.Role, h.Group)
		}
		ag := resolveSession(empID, botID, &link)
		if ag != nil {
			markSessionClaimed(ag.ID)
		}
		st, waitReason := ClassifyMissionSeatStatus(it, link.seat, empID, ag, now)
		claimedEmp[empID] = struct{}{}
		entry := ControlEmployee{
			ID:            empID,
			EmployeeID:    empID,
			BotID:         botID,
			MissionID:     it.ID,
			Name:          NonEmptyStr(name, empID),
			Role:          role,
			Level:         level,
			Room:          NonEmptyStr(m.Room, "product"),
			Seat:          min(link.seat, 3),
			Status:        st,
			TaskLabel:     it.Title,
			WaitReason:    waitReason,
			HasMission:    true,
			MissionPhase:  m.Phase,
			MissionStatus: it.Status,
			MissionCheck:  m.Check,
		}
		if ag != nil {
			entry.SessionID = ag.ID
			entry.Permissions = ag.PendingPermissions
			entry.Questions = ag.PendingQuestions
		}
		out = append(out, entry)
	}

	// 3. Resting bots not yet claimed by staff or missions.
	for i := range bots {
		b := &bots[i]
		if b.ID == "" {
			continue
		}
		if _, ok := claimedBot[b.ID]; ok {
			continue
		}
		if _, ok := claimedEmp[b.ID]; ok {
			continue
		}
		claimedBot[b.ID] = struct{}{}
		var ag *protocol.SessionSnapshot
		if b.HomeSessionID != "" {
			if si, ok := sessionByID[b.HomeSessionID]; ok {
				ag = &sessions[si]
				markSessionClaimed(ag.ID)
			}
		}
		st, waitReason := classifySessionStatus(ag)
		entry := ControlEmployee{
			ID:         b.ID,
			BotID:      b.ID,
			Name:       NonEmptyStr(b.Name, b.ID),
			Role:       NonEmptyStr(b.Purpose, b.Provider),
			Level:      0,
			Room:       "lounge",
			Seat:       -1,
			Status:     st,
			WaitReason: waitReason,
		}
		if ag != nil {
			entry.SessionID = ag.ID
			entry.TaskLabel = ag.Title
			entry.Permissions = ag.PendingPermissions
			entry.Questions = ag.PendingQuestions
		}
		out = append(out, entry)
	}

	// 4. Standalone live sessions from app.Sessions not claimed by Studio staff/missions/bots.
	// Pack all "session:" + ID strings (and optional "provider · model" roles) into one slab.
	standaloneStart := len(out)
	type standaloneSpan struct {
		idOff, idEnd     int32
		roleOff, roleEnd int32
	}
	var spanBuf [64]standaloneSpan
	spans := spanBuf[:0]
	var idSlab strings.Builder
	for i := range sessions {
		a := &sessions[i]
		if a.ID == "" || a.Archived || a.SideChatOf != "" {
			continue
		}
		if claimedSession != nil {
			if _, ok := claimedSession[a.ID]; ok {
				continue
			}
		}
		st, waitReason := classifySessionStatus(a)
		if a.Status == protocol.SessionStatusClosed && st == CtrlIdle {
			continue
		}
		// Keep active, errored, attention-needing, or recently active idle standalone sessions visible.
		if st == CtrlIdle && !a.UpdatedAt.IsZero() && now.Sub(a.UpdatedAt) > 24*time.Hour {
			continue
		}
		if len(spans) == 0 {
			idSlab.Grow((len(sessions) - i) * 24)
		}
		idOff := int32(idSlab.Len())
		idSlab.WriteString("session:")
		idSlab.WriteString(a.ID)
		idEnd := int32(idSlab.Len())
		var rOff, rEnd int32
		if a.Model != "" {
			rOff = int32(idSlab.Len())
			idSlab.WriteString(a.Provider)
			idSlab.WriteString(" · ")
			idSlab.WriteString(a.Model)
			rEnd = int32(idSlab.Len())
		}
		spans = append(spans, standaloneSpan{idOff: idOff, idEnd: idEnd, roleOff: rOff, roleEnd: rEnd})
		out = append(out, ControlEmployee{
			SessionID:   a.ID,
			Name:        NonEmptyStr(a.Title, a.Provider, a.ID),
			Role:        a.Provider,
			Level:       0,
			Room:        "engineering",
			Seat:        -1,
			Status:      st,
			TaskLabel:   NonEmptyStr(a.LastUserText, a.Cwd),
			WaitReason:  waitReason,
			Standalone:  true,
			Permissions: a.PendingPermissions,
			Questions:   a.PendingQuestions,
		})
	}
	if len(spans) > 0 {
		buf := idSlab.String()
		for i, sp := range spans {
			e := &out[standaloneStart+i]
			e.ID = buf[sp.idOff:sp.idEnd]
			if sp.roleEnd > sp.roleOff {
				e.Role = buf[sp.roleOff:sp.roleEnd]
			}
		}
	}

	sortControlRoster(out)
	return out
}

func sortControlRoster(out []ControlEmployee) {
	if len(out) <= 1 {
		return
	}
	type rosterSortKey struct {
		idx   int
		rank  uint8
		level int16
		seat  int16
	}
	var keyBuf [256]rosterSortKey
	var keys []rosterSortKey
	if len(out) <= len(keyBuf) {
		keys = keyBuf[:len(out)]
	} else {
		keys = make([]rosterSortKey, len(out))
	}
	for i := range out {
		keys[i] = rosterSortKey{
			idx:   i,
			rank:  uint8(controlStatusRank(out[i].Status)),
			level: int16(out[i].Level),
			seat:  int16(out[i].Seat),
		}
	}
	slices.SortStableFunc(keys, func(a, b rosterSortKey) int {
		if a.rank != b.rank {
			if a.rank < b.rank {
				return -1
			}
			return 1
		}
		if a.level != b.level {
			if a.level < b.level {
				return -1
			}
			return 1
		}
		ea, eb := &out[a.idx], &out[b.idx]
		if ea.Room != eb.Room {
			return strings.Compare(ea.Room, eb.Room)
		}
		if a.seat != b.seat {
			if a.seat < b.seat {
				return -1
			}
			return 1
		}
		// The people of missions come out of a map, so two of one name need a last word on who is first.
		return cmp.Or(strings.Compare(ea.Name, eb.Name), strings.Compare(ea.HostName, eb.HostName), strings.Compare(ea.ID, eb.ID))
	})
	for i := range keys {
		if keys[i].idx < 0 || keys[i].idx == i {
			keys[i].idx = -1
			continue
		}
		tmp := out[i]
		dst := i
		for {
			src := keys[dst].idx
			keys[dst].idx = -1
			if src == i {
				out[dst] = tmp
				break
			}
			out[dst] = out[src]
			dst = src
		}
	}
}

// MergeRemoteControlRoster appends online remote hosts' bots and standalone sessions to the active host's Control Room roster so the office reflects the whole cluster.
func MergeRemoteControlRoster(base []ControlEmployee, remotes []state.RemoteHost, now time.Time) []ControlEmployee {
	if len(remotes) == 0 {
		return base
	}
	var seenSession map[string]struct{}
	for i := range base {
		if base[i].SessionID != "" {
			if seenSession == nil {
				seenSession = make(map[string]struct{}, len(base))
			}
			seenSession[base[i].SessionID] = struct{}{}
		}
	}
	out := base
	added := false
	for hi := range remotes {
		h := &remotes[hi]
		if h.Status == state.RemoteOffline || (len(h.Bots) == 0 && len(h.Sessions) == 0) {
			continue
		}
		var sessByID map[string]int
		if len(h.Sessions) > 0 && len(h.Bots) > 0 {
			sessByID = make(map[string]int, len(h.Sessions))
			for si := range h.Sessions {
				sessByID[h.Sessions[si].ID] = si
			}
		}
		var claimed map[string]struct{}
		for bi := range h.Bots {
			b := &h.Bots[bi]
			if b.ID == "" {
				continue
			}
			var ag *protocol.SessionSnapshot
			if b.HomeSessionID != "" && sessByID != nil {
				if si, ok := sessByID[b.HomeSessionID]; ok {
					ag = &h.Sessions[si]
					if claimed == nil {
						claimed = make(map[string]struct{}, len(h.Bots))
					}
					claimed[ag.ID] = struct{}{}
				}
			}
			st, waitReason := classifySessionStatus(ag)
			entry := ControlEmployee{
				ID:         state.RemoteHostKey(h.ID, b.ID),
				HostID:     h.ID,
				HostName:   h.Name,
				BotID:      b.ID,
				Name:       NonEmptyStr(b.Name, b.ID),
				Role:       NonEmptyStr(b.Purpose, b.Provider),
				Level:      0,
				Room:       "lounge",
				Seat:       -1,
				Status:     st,
				WaitReason: waitReason,
			}
			if ag != nil {
				entry.SessionID = ag.ID
				entry.TaskLabel = ag.Title
				entry.Permissions = ag.PendingPermissions
				entry.Questions = ag.PendingQuestions
			}
			if !added {
				out = slices.Clone(base)
				added = true
			}
			out = append(out, entry)
		}
		for si := range h.Sessions {
			a := &h.Sessions[si]
			if a.ID == "" || a.Archived || a.SideChatOf != "" {
				continue
			}
			if claimed != nil {
				if _, ok := claimed[a.ID]; ok {
					continue
				}
			}
			if seenSession != nil {
				if _, ok := seenSession[a.ID]; ok {
					continue
				}
			}
			st, waitReason := classifySessionStatus(a)
			if a.Status == protocol.SessionStatusClosed && st == CtrlIdle {
				continue
			}
			if st == CtrlIdle && !a.UpdatedAt.IsZero() && now.Sub(a.UpdatedAt) > 24*time.Hour {
				continue
			}
			role := a.Provider
			if a.Model != "" {
				role = a.Provider + " · " + a.Model
			}
			if !added {
				out = slices.Clone(base)
				added = true
			}
			out = append(out, ControlEmployee{
				ID:          "session:" + state.RemoteHostKey(h.ID, a.ID),
				HostID:      h.ID,
				HostName:    h.Name,
				SessionID:   a.ID,
				Name:        NonEmptyStr(a.Title, a.Provider, a.ID),
				Role:        role,
				Level:       0,
				Room:        "engineering",
				Seat:        -1,
				Status:      st,
				TaskLabel:   NonEmptyStr(a.LastUserText, a.Cwd),
				WaitReason:  waitReason,
				Standalone:  true,
				Permissions: a.PendingPermissions,
				Questions:   a.PendingQuestions,
			})
		}
	}
	if !added {
		return base
	}
	sortControlRoster(out)
	return out
}

type controlCommandRoute string

const (
	RouteSteer       controlCommandRoute = "steer"
	RouteSession     controlCommandRoute = "session"
	RouteMissionNote controlCommandRoute = "mission_note"
	RouteDispatch    controlCommandRoute = "dispatch"
)

type controlCommandPlan struct {
	Route     controlCommandRoute
	SessionID string
	MissionID string
	BotID     string
	Room      string
	Level     int
	Text      string
	BeamKind  string
}

// PlanControlCommand chooses the right dispatch mechanism for an inline command directed at an employee.
func PlanControlCommand(emp ControlEmployee, text string) controlCommandPlan {
	text = strings.TrimSpace(text)
	room := emp.Room
	if room == "" || room == "lobby" || room == "lounge" {
		room = "product"
	}
	if emp.SessionID != "" {
		if emp.Status == CtrlWorking || emp.Status == CtrlThinking {
			return controlCommandPlan{Route: RouteSteer, SessionID: emp.SessionID, Room: emp.Room, Level: emp.Level, Text: text, BeamKind: "command"}
		}
		return controlCommandPlan{Route: RouteSession, SessionID: emp.SessionID, Room: emp.Room, Level: emp.Level, Text: text, BeamKind: "command"}
	}
	if emp.HasMission && emp.MissionID != "" && emp.MissionStatus != protocol.BotItemClosed {
		return controlCommandPlan{Route: RouteMissionNote, MissionID: emp.MissionID, Room: emp.Room, Level: emp.Level, Text: text, BeamKind: "command"}
	}
	return controlCommandPlan{Route: RouteDispatch, BotID: emp.BotID, Room: room, Level: emp.Level, Text: text, BeamKind: "dispatch"}
}

// ReassignEmployeePayload prepares the StudioEmployee mutation and 3D transfer beam for moving an employee to another room or floor.
func ReassignEmployeePayload(emp ControlEmployee, targetLevel int, targetRoom string, beamID uint64) (protocol.StudioEmployee, CommandBeam, bool) {
	if emp.StaffRecord == nil || targetRoom == "" {
		return protocol.StudioEmployee{}, CommandBeam{}, false
	}
	updated := *emp.StaffRecord
	if updated.Level == targetLevel && updated.Room == targetRoom {
		return protocol.StudioEmployee{}, CommandBeam{}, false
	}
	fromRoom := updated.Room
	updated.Level = targetLevel
	updated.Upper = targetLevel > 0
	updated.Room = targetRoom
	updated.Seat = 0
	beam := CommandBeam{
		ID:       beamID,
		FromRoom: fromRoom,
		ToRoom:   targetRoom,
		ToSeat:   -1,
		Kind:     "reassign",
		Duration: 3.0,
	}
	return updated, beam, true
}

// PickAutoDispatchRoom picks the least-busy assignable room on the given floor. The host refuses project work in engineering and launch without a check command, which this deck does not ask for, so a project order goes to another room.
func PickAutoDispatchRoom(list []ControlEmployee, level int, project bool) string {
	busy := map[string]int{}
	staffed := map[string]int{}
	for _, e := range list {
		if e.Level != level {
			continue
		}
		staffed[e.Room]++
		if e.Status == CtrlWorking || e.Status == CtrlThinking || e.Status == CtrlAttention {
			busy[e.Room]++
		}
	}
	bestRoom := "product"
	bestScore := 1 << 30
	for _, r := range Rooms {
		if !r.Assignable() || project && (r.ID == "engineering" || r.ID == "launch") {
			continue
		}
		score := busy[r.ID]*10 - min(staffed[r.ID], 3)
		if score < bestScore {
			bestScore = score
			bestRoom = r.ID
		}
	}
	return bestRoom
}

// ControlRoomDeps collects the reactive handles needed by the Central Control Room HUD.
type ControlRoomDeps struct {
	App            *state.AppState
	Game           *state.StudioState
	Kind           func() string
	Floors         func() int
	FloorIndex     *core.Signal[int]
	House          *core.Persisted[OfficeFloors]
	Items          func() []protocol.BotItem
	Find           func(string) protocol.BotItem
	Bots           func() []protocol.Bot
	RoomName       func(string, int) string
	ProjectID      func() string
	SeatCount      func() int
	SelectedID     *core.Signal[string]
	FocusRoom      *core.Signal[string]
	FocusSeat      *core.Signal[int]
	EmitBeam       func(fromRoom, toRoom string, toSeat int, kind string)
	ExitControl    func()
	DefaultStarter func(room string, level int) protocol.BotCreateRequest
}

var nextBeamSeq atomic.Uint64

func NewBeamID() uint64 {
	return nextBeamSeq.Add(1)
}
