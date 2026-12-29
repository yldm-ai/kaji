package officefloor

import "github.com/yldm-ai/kaji/packages/protocol"

// stationCount is how many desks each desk room of a floor has. The scenes in kaji-assets/studio place them, and TestDepartmentPlans in ui/studio compares the two.
func stationCount(level int, id string) int {
	if level < 0 || level >= protocol.StudioFloors {
		return 0
	}
	switch id {
	case "product":
		return [protocol.StudioFloors]int{2, 4, 4, 2, 4}[level]
	case "design":
		return [protocol.StudioFloors]int{1, 2, 4, 4, 2}[level]
	case "engineering":
		return [protocol.StudioFloors]int{2, 2, 4, 4, 4}[level]
	case "launch":
		return [protocol.StudioFloors]int{4, 2, 4, 4, 4}[level]
	case "data":
		return [protocol.StudioFloors]int{4, 2, 3, 2, 3}[level]
	case "marketing":
		return [protocol.StudioFloors]int{4, 4, 4, 3, 3}[level]
	case "support":
		return [protocol.StudioFloors]int{4, 2, 2, 3, 4}[level]
	case "ops":
		return [protocol.StudioFloors]int{4, 2, 4, 2, 4}[level]
	case "security":
		return [protocol.StudioFloors]int{4, 2, 3, 2, 2}[level]
	default:
		return 0
	}
}

// DeskCapacity is how many staff a room seats in a company with this many specialist desks per room (protocol.StudioProfile.Hires). It excludes reception, lounge and meeting seats.
func DeskCapacity(level int, id string, hires int) int {
	return min(stationCount(level, id), 1+ActiveHires(hires))
}

// ActiveHires is the number of specialist desks per room, 1 to protocol.MaxStudioHires; any other value reads as protocol.MaxStudioHires.
func ActiveHires(hires int) int {
	if hires < 1 || hires > protocol.MaxStudioHires {
		return protocol.MaxStudioHires
	}
	return hires
}
