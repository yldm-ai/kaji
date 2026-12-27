package studio

import "github.com/yldm-ai/kaji/apps/kaji/internal/ui/officefloor"

// Floor is officefloor.Floor with the methods that read the layout of the scene.
type Floor officefloor.Floor

type (
	AimHints     = officefloor.AimHints
	CommandBeam  = officefloor.CommandBeam
	Crew         = officefloor.Crew
	ScreenReport = officefloor.ScreenReport
	SeatLabels   = officefloor.SeatLabels
	Workload     = officefloor.Workload
)

const (
	SeatIdle          = officefloor.SeatIdle
	SeatWorking       = officefloor.SeatWorking
	SeatThinking      = officefloor.SeatThinking
	SeatAttention     = officefloor.SeatAttention
	SeatError         = officefloor.SeatError
	SeatCelebrating   = officefloor.SeatCelebrating
	PickStar          = officefloor.PickStar
	ToggleAtlas       = officefloor.ToggleAtlas
	Department        = officefloor.Department
	ProjectBoard      = officefloor.ProjectBoard
	CEOOffice         = officefloor.CEOOffice
	LiftA             = officefloor.LiftA
	LiftB             = officefloor.LiftB
	LiftReady         = officefloor.LiftReady
	LiftTransfer      = officefloor.LiftTransfer
	LiftDone          = officefloor.LiftDone
	ToggleCamera      = officefloor.ToggleCamera
	ResumeFloor       = officefloor.ResumeFloor
	Playtest          = officefloor.Playtest
	LiveBoard         = officefloor.LiveBoard
	MeetingTable      = officefloor.MeetingTable
	Library           = officefloor.Library
	Operations        = officefloor.Operations
	ToggleControlRoom = officefloor.ToggleControlRoom
	EnterStreet       = officefloor.EnterStreet
	EnterOffice       = officefloor.EnterOffice
	LeaveOffice       = officefloor.LeaveOffice
	MinimapWidth      = officefloor.MinimapWidth
	MinimapHeight     = officefloor.MinimapHeight
)

func (f Floor) approvals() []bool { return officefloor.Floor(f).Approvals() }

// Progress is how many stages of the product are accepted, of how many.
func (f Floor) Progress() string { return officefloor.Floor(f).Progress() }
