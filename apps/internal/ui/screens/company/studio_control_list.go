package company

import (
	"slices"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// ControlSection is what an employee is doing, in the order the lists of the staff show it.
type ControlSection uint8

const (
	SectionNeeds ControlSection = iota
	SectionFailed
	SectionReady
	SectionWorking
	SectionIdle
)

// ControlNeedKind is what an employee waits for.
type ControlNeedKind uint8

const (
	NeedNothing ControlNeedKind = iota
	NeedPermission
	NeedQuestion
	NeedPlan
	NeedAccept
	// needLook is a wait the room cannot answer, such as an order stopped for its owner; opening the employee or the chat does.
	NeedLook
)

// controlNeed is the first thing an employee waits for, as the list and the employee's page ask it.
type controlNeed struct {
	Kind ControlNeedKind
	// ID is the request's, or the order's.
	ID         string
	Permission protocol.SessionPermissionRequest
	Question   protocol.SessionQuestionRequest
	Since      time.Time
}

// ControlNeedOf is what e waits for. A permission comes before a question, which comes before its order.
func ControlNeedOf(e ControlEmployee) controlNeed {
	switch {
	case len(e.Permissions) > 0:
		p := e.Permissions[0]
		return controlNeed{Kind: NeedPermission, ID: p.ID, Permission: p, Since: p.CreatedAt}
	case len(e.Questions) > 0:
		q := e.Questions[0]
		kind := NeedQuestion
		if q.Kind == "plan" {
			kind = NeedPlan
		}
		return controlNeed{Kind: kind, ID: q.ID, Question: q, Since: q.CreatedAt}
	case e.HasMission && e.MissionPhase == "review" && e.MissionStatus == protocol.BotItemNeedsYou && e.Status == CtrlAttention:
		return controlNeed{Kind: NeedAccept, ID: e.MissionID}
	case e.Status == CtrlAttention:
		// A session that stopped with a result or an error waits to be read, not answered.
		if k := protocol.AttentionKind(e.WaitReason); k != protocol.AttentionFinished && k != protocol.AttentionError {
			return controlNeed{Kind: NeedLook, ID: e.ID}
		}
	}
	return controlNeed{}
}

func ControlSectionOf(e ControlEmployee) ControlSection {
	if ControlNeedOf(e).Kind != NeedNothing {
		return SectionNeeds
	}
	switch e.Status {
	case CtrlError:
		return SectionFailed
	case CtrlAttention:
		if protocol.AttentionKind(e.WaitReason) == protocol.AttentionError {
			return SectionFailed
		}
		return SectionReady
	case CtrlWorking, CtrlThinking:
		return SectionWorking
	}
	return SectionIdle
}

// SpeakForOrders leaves an order's own wait, to be accepted or resumed, with one of its team, so a decision is asked once: its lead, else the first in the list. The others rest until it is made. What a session asks or failed at itself stays with that session.
func SpeakForOrders(list []ControlEmployee, lead func(missionID string) string) []ControlEmployee {
	type wait struct {
		order, reason string
		section       ControlSection
	}
	waits := func(e *ControlEmployee) (wait, bool) {
		if !e.HasMission || e.MissionID == "" || len(e.Permissions)+len(e.Questions) > 0 {
			return wait{}, false
		}
		s := ControlSectionOf(*e)
		return wait{e.MissionID, e.WaitReason, s}, s == SectionNeeds || s == SectionFailed
	}
	var speaker map[wait]int
	hasDup := false
	for i := range list {
		e := &list[i]
		if w, ok := waits(e); ok {
			if speaker == nil {
				speaker = make(map[wait]int, 4)
			}
			if _, taken := speaker[w]; !taken {
				speaker[w] = i
			} else {
				hasDup = true
				if e.Name == lead(e.MissionID) {
					speaker[w] = i
				}
			}
		}
	}
	if !hasDup {
		return list
	}
	out := slices.Clone(list)
	for i := range list {
		if w, ok := waits(&list[i]); ok && speaker[w] != i {
			out[i].Status, out[i].WaitReason, out[i].SpokenFor = CtrlIdle, "", true
		}
	}
	return out
}

// resumable reports whether e's order stopped in a way Resume continues.
func (e ControlEmployee) Resumable() bool {
	return e.HasMission && !e.SpokenFor && (e.MissionPhase == "stopped" || e.MissionPhase == "queue-error" || e.Status == CtrlError)
}

func containsFoldLower(s, lowerQ string) bool {
	if len(lowerQ) == 0 {
		return true
	}
	if len(s) < len(lowerQ) {
		return false
	}
	for i := 0; i < len(lowerQ); i++ {
		if lowerQ[i] >= 0x80 {
			return strings.Contains(strings.ToLower(s), lowerQ)
		}
	}
	lo := lowerQ[0]
	hi := lo
	if lo >= 'a' && lo <= 'z' {
		hi = lo - ('a' - 'A')
	}
	n := len(lowerQ)
	limit := len(s) - n
	for i := 0; i <= limit; {
		rem := s[i : limit+1]
		var idx int
		if lo == hi {
			idx = strings.IndexByte(rem, lo)
		} else {
			iLo := strings.IndexByte(rem, lo)
			switch {
			case iLo == 0:
				idx = 0
			case iLo > 0:
				if iHi := strings.IndexByte(rem[:iLo], hi); iHi >= 0 {
					idx = iHi
				} else {
					idx = iLo
				}
			default:
				idx = strings.IndexByte(rem, hi)
			}
		}
		if idx < 0 {
			return false
		}
		i += idx
		matched := true
		for j := 1; j < n; j++ {
			c := s[i+j]
			if c >= 'A' && c <= 'Z' {
				c += 'a' - 'A'
			}
			if c != lowerQ[j] {
				matched = false
				break
			}
		}
		if matched {
			return true
		}
		i++
	}
	return false
}

// MatchControl reports whether e answers a search for query in its name, role, department or task.
func MatchControl(e ControlEmployee, department, query string) bool {
	q := strings.TrimSpace(query)
	if q == "" {
		return true
	}
	hasUpperOrNonASCII := false
	for i := 0; i < len(q); i++ {
		c := q[i]
		if c >= 0x80 || (c >= 'A' && c <= 'Z') {
			hasUpperOrNonASCII = true
			break
		}
	}
	if hasUpperOrNonASCII {
		q = strings.ToLower(q)
	}
	return containsFoldLower(e.Name, q) ||
		containsFoldLower(e.Role, q) ||
		containsFoldLower(department, q) ||
		containsFoldLower(e.TaskLabel, q)
}
