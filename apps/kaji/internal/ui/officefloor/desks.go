package officefloor

import "github.com/yldm-ai/kaji/packages/protocol"

// stations is how many desks each desk room of a floor has. The scenes in kaji-assets/studio place them, and TestDepartmentPlans in ui/studio compares the two.
var stations = [protocol.StudioFloors]map[string]int{
	{"product": 2, "design": 1, "engineering": 2, "launch": 4, "data": 4, "marketing": 4, "support": 4, "ops": 4, "security": 4},
	{"product": 4, "design": 2, "engineering": 2, "launch": 2, "data": 2, "marketing": 4, "support": 2, "ops": 2, "security": 2},
	{"product": 4, "design": 4, "engineering": 4, "launch": 4, "data": 3, "marketing": 4, "support": 2, "ops": 4, "security": 3},
	{"product": 2, "design": 4, "engineering": 4, "launch": 4, "data": 2, "marketing": 3, "support": 3, "ops": 2, "security": 2},
	{"product": 4, "design": 2, "engineering": 4, "launch": 4, "data": 3, "marketing": 3, "support": 4, "ops": 4, "security": 2},
}

// DeskCapacity is how many staff a room seats in a company with this many specialist desks per room (protocol.StudioProfile.Hires). It excludes reception, lounge and meeting seats.
func DeskCapacity(level int, id string, hires int) int {
	return min(stations[level][id], 1+ActiveHires(hires))
}

// ActiveHires is the number of specialist desks per room, 1 to protocol.MaxStudioHires; any other value reads as protocol.MaxStudioHires.
func ActiveHires(hires int) int {
	if hires < 1 || hires > protocol.MaxStudioHires {
		return protocol.MaxStudioHires
	}
	return hires
}
