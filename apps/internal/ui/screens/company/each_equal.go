package company

import (
	"reflect"
	"slices"

	"github.com/yldm-ai/kaji/apps/internal/state"
)

func equalControlEmployee(a, b ControlEmployee) bool {
	if a.ID != b.ID ||
		a.HostID != b.HostID ||
		a.HostName != b.HostName ||
		a.EmployeeID != b.EmployeeID ||
		a.BotID != b.BotID ||
		a.SessionID != b.SessionID ||
		a.MissionID != b.MissionID ||
		a.Name != b.Name ||
		a.Role != b.Role ||
		a.Level != b.Level ||
		a.Room != b.Room ||
		a.Seat != b.Seat ||
		a.Status != b.Status ||
		a.TaskLabel != b.TaskLabel ||
		a.WaitReason != b.WaitReason ||
		a.Standalone != b.Standalone ||
		a.OffDuty != b.OffDuty ||
		a.HasMission != b.HasMission ||
		a.MissionPhase != b.MissionPhase ||
		a.MissionStatus != b.MissionStatus ||
		a.MissionCheck != b.MissionCheck ||
		a.SpokenFor != b.SpokenFor ||
		len(a.Permissions) != len(b.Permissions) ||
		len(a.Questions) != len(b.Questions) {
		return false
	}
	if !state.EqualStudioEmployeePtr(a.StaffRecord, b.StaffRecord) {
		return false
	}
	// Few people wait for an answer at once, and what they ask has many parts.
	return (len(a.Permissions) == 0 || reflect.DeepEqual(a.Permissions, b.Permissions)) && (len(a.Questions) == 0 || reflect.DeepEqual(a.Questions, b.Questions))
}

func equalControlEmployees(a, b []ControlEmployee) bool {
	return slices.EqualFunc(a, b, equalControlEmployee)
}
