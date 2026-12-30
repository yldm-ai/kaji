package office

import (
	"slices"
	"strconv"

	"github.com/yldm-ai/kaji/apps/internal/ui/officefloor"
	companydata "github.com/yldm-ai/kaji/apps/internal/ui/screens/company"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type swarmPod struct {
	group   string
	room    int
	people  []int
	total   int
	running int
}
type swarmWing []swarmPod

var swarmWingRoomOrder = func() []int {
	ids := []string{"engineering", "launch", "ops", "marketing", "design", "product", "data", "support", "security"}
	out := make([]int, 0, len(ids))
	for _, id := range ids {
		for i := range companydata.Rooms {
			if companydata.Rooms[i].ID == id {
				out = append(out, i)
				break
			}
		}
	}
	return out
}()

func equalSwarmPod(a, b swarmPod) bool {
	return a.group == b.group && a.room == b.room && a.total == b.total && a.running == b.running && slices.Equal(a.people, b.people)
}

func equalSwarmWings(a, b []swarmWing) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !slices.EqualFunc(a[i], b[i], equalSwarmPod) {
			return false
		}
	}
	return true
}

// Allocate whole teams before assigning desks. Keep membership and locations stable across status updates.
func swarmWings(m *protocol.StudioMission, hires int) []swarmWing {
	if m == nil || !m.NativeSwarm || len(m.Tasks) == 0 || len(m.Hires) != len(m.Tasks) {
		return nil
	}
	// Precompute candidate rooms and their capacities once per call.
	type roomCap struct {
		room int
		cap  int
	}
	var baseRoomsBuf [12]roomCap
	baseRooms := baseRoomsBuf[:0]
	for _, roomIdx := range swarmWingRoomOrder {
		if c := officefloor.DeskCapacity(m.Level, companydata.Rooms[roomIdx].ID, hires); c > 0 {
			baseRooms = append(baseRooms, roomCap{room: roomIdx, cap: c})
		}
	}
	if len(baseRooms) == 0 {
		return nil
	}

	nHires := len(m.Hires)
	var groupIdxBuf [64]int
	var groupOf []int
	if nHires <= len(groupIdxBuf) {
		groupOf = groupIdxBuf[:nHires]
	} else {
		groupOf = make([]int, nHires)
	}
	var groupCountsBuf [16]int
	groupCounts := groupCountsBuf[:0]
	var groups []swarmPod
	var byName map[string]int
	if nHires > 8 {
		byName = make(map[string]int, min(nHires, 16))
	}
	for i := range m.Hires {
		h := &m.Hires[i]
		group := h.Group
		if group == "" {
			group = h.Role
		}
		n := -1
		if byName != nil {
			if idx, ok := byName[group]; ok {
				n = idx
			}
		} else {
			for j := range groups {
				if groups[j].group == group {
					n = j
					break
				}
			}
		}
		if n < 0 {
			n = len(groups)
			if byName != nil {
				byName[group] = n
			}
			groups = append(groups, swarmPod{group: group})
			groupCounts = append(groupCounts, 0)
		}
		groupOf[i] = n
		groupCounts[n]++
	}
	peopleSlab := make([]int, nHires)
	off := 0
	for j, c := range groupCounts {
		groups[j].people = peopleSlab[off : off : off+c]
		off += c
	}
	for i := range nHires {
		g := groupOf[i]
		groups[g].people = append(groups[g].people, i)
	}
	if len(groups) > 1 {
		slices.SortStableFunc(groups, func(a, b swarmPod) int { return len(b.people) - len(a.people) })
	}
	var wings []swarmWing
	var freeBuf [12]roomCap
	free := freeBuf[:0]
	for _, group := range groups {
		for left := group.people; len(left) > 0; {
			if len(free) == 0 {
				wings = append(wings, make(swarmWing, 0, len(baseRooms)))
				free = append(freeBuf[:0], baseRooms...)
			}
			best, size := 0, 0
			for j, rc := range free {
				capacity := rc.cap
				if size == 0 || (size < len(left) && capacity > size) || (size >= len(left) && capacity >= len(left) && capacity < size) {
					best, size = j, capacity
				}
			}
			n := min(size, len(left))
			pod := swarmPod{room: free[best].room, group: group.group, people: left[:n], total: len(group.people)}
			for _, i := range pod.people {
				if m.Tasks[i].Status == "running" {
					pod.running++
				}
			}
			wings[len(wings)-1] = append(wings[len(wings)-1], pod)
			free = slices.Delete(free, best, best+1)
			left = left[n:]
		}
	}
	return wings
}

func appendTwoDigits(b []byte, n int) []byte {
	if n >= 0 && n < 10 {
		b = append(b, '0', byte('0'+n))
		return b
	}
	return strconv.AppendInt(b, int64(n), 10)
}

func isNumberedHireName(name string, num int) bool {
	if len(name) < 3 || name[0] != '#' {
		return false
	}
	var buf [16]byte
	b := appendTwoDigits(append(buf[:0], '#'), num)
	return name == string(b)
}

func wingCrews(it protocol.BotItem, pods swarmWing, title func(companydata.StudioRoom) string) *[12]officefloor.Crew {
	var crews [12]officefloor.Crew
	for i, r := range companydata.Rooms {
		crews[i] = officefloor.Crew{Room: r.ID, Title: title(r), Active: -1}
	}
	m := it.Studio
	var buf [128]byte
	for desk, pod := range pods {
		c := &crews[pod.room]
		b := strconv.AppendInt(buf[:0], int64(desk+1), 10)
		b = append(b, " · "...)
		b = append(b, pod.group...)
		c.Title = string(b)
		c.Job = it.ID
		c.Report.Number = it.Number
		c.Report.Source = pod.group
		c.Workload.Tasks = len(pod.people)
		for seat, i := range pod.people {
			h, t := &m.Hires[i], &m.Tasks[i]
			c.Keys[seat], c.Employees[seat] = t.SessionID, h.EmployeeID
			num := i + 1
			displayName := h.Name
			if isNumberedHireName(displayName, num) {
				displayName = h.Role
			}
			b = appendTwoDigits(buf[:0], num)
			b = append(b, " · "...)
			b = append(b, displayName...)
			c.Names[seat] = string(b)
			c.Looks[seat] = protocol.DefaultStudioLeadLook(c.Room, h.EmployeeID) + 1
			b = appendTwoDigits(buf[:0], num)
			b = append(b, ' ')
			b = append(b, t.Status...)
			b = append(b, ' ')
			b = append(b, h.Role...)
			c.Report.Output[seat] = string(b)
			switch t.Status {
			case "running":
				c.Working[seat] = true
				c.Active = seat
				c.Workload.Running++
			case "blocked":
				c.Workload.Blocked++
			case "integrated":
				c.Workload.Integrated++
			}
		}
		c.Report.Tasks, c.Report.Running, c.Report.Blocked, c.Report.Integrated = c.Workload.Tasks, c.Workload.Running, c.Workload.Blocked, c.Workload.Integrated
		if c.Workload.Running > 0 {
			c.Phase = "building"
		} else if c.Workload.Blocked > 0 {
			c.Phase = "stopped"
		} else {
			c.Phase = "idle"
		}
	}
	return &crews
}
