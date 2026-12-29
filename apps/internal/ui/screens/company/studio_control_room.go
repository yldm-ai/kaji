package company

import (
	"cmp"
	"slices"
	"strings"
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
	if ag.Status == protocol.SessionStatusError || ag.LastError != "" {
		return CtrlError, ag.LastError
	}
	if ag.AttentionRequired {
		return CtrlAttention, ag.AttentionReason
	}
	switch ag.Status {
	case protocol.SessionStatusRunning:
		return CtrlWorking, ""
	case protocol.SessionStatusInitializing:
		return CtrlThinking, ""
	default:
		return CtrlIdle, ""
	}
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

	// Map each employee ID to their highest-priority Studio mission using slice indices to avoid copying large BotItem/SessionSnapshot structs.
	type missionLink struct {
		itemIdx int
		seat    int
		prio    int
	}
	var studioList []protocol.BotItem
	var bestMission map[string]missionLink
	if len(items) > 0 {
		studioList = OfficeItems(items, "")
	}
	if len(studioList) > 0 {
		var replaced map[string]struct{}
		for i := range studioList {
			st := studioList[i].Studio
			if st.Previous != "" && st.QueuedAt == nil {
				if replaced == nil {
					replaced = make(map[string]struct{}, 8)
				}
				replaced[st.Previous] = struct{}{}
			}
		}
		bestMission = make(map[string]missionLink, len(studioList)*2)
		for i := range studioList {
			it := &studioList[i]
			if it.Studio == nil {
				continue
			}
			prio := OfficePriorityPtr(it)
			if prio < 0 {
				prio = 0
			} else if prio > 0 && replaced != nil && it.Studio.Phase == "stopped" {
				if _, rep := replaced[it.ID]; rep {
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
				if !exists || prio > prev.prio || (prio == prev.prio && it.UpdatedAt.After(studioList[prev.itemIdx].UpdatedAt)) {
					bestMission[empID] = missionLink{itemIdx: i, seat: seat, prio: prio}
				}
			}
		}
	}

	var sessionByID map[string]int
	if len(sessions) > 0 && (len(bestMission) > 0 || len(bots) > 0) {
		sessionByID = make(map[string]int, len(sessions))
		for i := range sessions {
			sessionByID[sessions[i].ID] = i
		}
	}
	var botByID map[string]int
	if len(bots) > 0 {
		botByID = make(map[string]int, len(bots))
		for i := range bots {
			botByID[bots[i].ID] = i
		}
	}

	var claimedEmp map[string]struct{}
	if len(bestMission) > 0 || len(bots) > 0 {
		claimedEmp = make(map[string]struct{}, len(staff)+len(bestMission))
	}
	var claimedBot map[string]struct{}
	if len(bots) > 0 {
		claimedBot = make(map[string]struct{}, len(bots))
	}
	var claimedSession map[string]struct{}
	markSessionClaimed := func(id string) {
		if claimedSession == nil {
			claimedSession = make(map[string]struct{}, len(staff)+len(bots))
		}
		claimedSession[id] = struct{}{}
	}

	resolveSession := func(empID, botID string, link *missionLink) *protocol.SessionSnapshot {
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
		var linkPtr *missionLink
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

	slices.SortStableFunc(out, func(a, b ControlEmployee) int {
		if ra, rb := controlStatusRank(a.Status), controlStatusRank(b.Status); ra != rb {
			return ra - rb
		}
		if a.Level != b.Level {
			return a.Level - b.Level
		}
		if a.Room != b.Room {
			return strings.Compare(a.Room, b.Room)
		}
		if a.Seat != b.Seat {
			return a.Seat - b.Seat
		}
		// The people of missions come out of a map, so two of one name need a last word on who is first.
		return cmp.Or(strings.Compare(a.Name, b.Name), strings.Compare(a.ID, b.ID))
	})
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
