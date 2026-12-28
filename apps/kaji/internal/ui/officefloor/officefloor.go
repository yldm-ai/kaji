// Package officefloor describes a floor of the company's office: who sits where, what the screens show and what a press means. It holds no scene, so the phone reads the company without the 3D world, which ui/studio draws from the same values.
package officefloor

import (
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/screens/company"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Floor is what the office shows. ui/studio draws it.
type Floor struct {
	MapTitle string
	Level    int
	// Kind is the company type (protocol.StudioKinds) that names the rooms on the office screens; empty reads as a game studio.
	Kind string
	// Floors is the number of active floors in the company profile; zero reads as protocol.StudioFloors.
	Floors int
	// Hires is the number of specialist desks beside the lead's seat in each desk room (protocol.StudioProfile.Hires); zero reads as protocol.MaxStudioHires. The scene furnishes and seats only those.
	Hires int
	// Hints labels the first-person crosshair and object view in the screen's language.
	Hints AimHints
	// SeatLabels names the people's states for assistive technology in the screen's language.
	SeatLabels   SeatLabels
	WingOverview bool
	Wing         int
	// Rendered counts successful 3D frames while the live board is mounted, on the engine goroutine.
	Rendered *uint64
	// SceneClick lets the exposed canvas dismiss a browsing sidebar before picking a target.
	SceneClick                                 bool
	Room                                       string
	Names                                      [4]string
	Selected, Active                           int
	Menu                                       bool
	Portrait                                   bool
	Star, Spirit, Map, Closeup, Explore, Night bool
	Jump, Approach, Walk, Gate                 int
	Entry                                      int
	Crossing                                   Crossing
	// Office lays the rooms out around one hall instead of swapping a single set.
	Office bool
	// Crews holds every office room's people in the studio's room order when Office; nil when !Office. It is a pointer so Floor stays comparable for core.NewMemo: build a new array when anything changes and never mutate a published one.
	Crews                  *[12]Crew
	Board, Executive       string
	Accepted               [4]bool
	Company                bool
	Stages                 [len(protocol.StudioCycle)]bool
	Product                string
	Evening, Upper         bool
	FirstPerson            bool
	Lift                   int // 0 closed, 1 or 2 for the called car
	LiftDepart, LiftCancel bool
	Finish, Furniture      int
	HidePlants             bool
	// ControlRoom enables the elevated tactical 3D Central Control Room overview with floor-wide telemetry and dispatch beams.
	ControlRoom      bool
	FocusRoom        string
	FocusSeat        int
	SelectedEmployee string
	// CommandBeams is a pointer so Floor stays comparable for core.NewMemo.
	CommandBeams *[]CommandBeam
}

// Crossing is where the player passes the gate between the campus and the street, and which way they look.
type Crossing struct{ Offset, Orbit float32 }

// Approvals tells which stages of the product are accepted.
func (f Floor) Approvals() []bool {
	if f.Company {
		return f.Stages[:]
	}
	return f.Accepted[:]
}

// Progress is how many stages are accepted, of how many.
func (f Floor) Progress() string {
	approvals := f.Approvals()
	approved := 0
	for _, ok := range approvals {
		if ok {
			approved++
		}
	}
	return strconv.Itoa(approved) + " / " + strconv.Itoa(len(approvals))
}

// Seat status values for Crew.SeatStatuses.
const (
	SeatIdle        = "idle"
	SeatWorking     = "working"
	SeatThinking    = "thinking"
	SeatAttention   = "attention"
	SeatError       = "error"
	SeatCelebrating = "celebrating"
)

type CommandBeam = company.CommandBeam

// NewCommandBeams returns a comparable pointer for Floor.CommandBeams.
func NewCommandBeams(beams ...CommandBeam) *[]CommandBeam {
	if len(beams) == 0 {
		return nil
	}
	cp := make([]CommandBeam, len(beams))
	copy(cp, beams)
	return &cp
}

// Crew is who sits in one office room and what they are doing.
type Crew struct {
	Working      [4]bool
	SeatStatuses [4]string // "" | "idle" | "working" | "thinking" | "attention" | "error" | "celebrating"
	Reporting    bool      // The lead presenting the oldest outstanding sign-off at the executive desk.
	Job          string
	Report       ScreenReport
	Workload     Workload
	Looks        [4]int    // One-based wardrobe number. Zero uses the legacy identity.
	Employees    [4]string // Stable roster identity, independent of per-assignment conversation IDs.
	Room, Title  string    // Title = rooms[i].title(cx), localized
	Names        [4]string // 0 lead/receptionist, 1..3 hires; lounge: up to 4 resting bots
	Keys         [4]string // bot ID (lead, lounge bots) or session ID (hires); "" = empty seat
	Active       int       // -1 none, 0 lead, 1..3 hire
	Phase        string    // planning|building|reviewing|review|"" ; "rest" lounge; "reception" lobby
	NeedsYou     bool
}

// Headcount is how many of the room's four seats are taken.
func (c Crew) Headcount() int {
	n := 0
	for _, name := range c.Names {
		if name != "" {
			n++
		}
	}
	return n
}

// Dot is the colour of a room's status dot: amber when it needs the CEO, violet while the lead plans or reviews, cyan while the team builds and grey otherwise.
func (c Crew) Dot() core.Color {
	switch {
	case c.Phase == "stopped":
		return core.RGB(0xff6b60)
	case c.NeedsYou:
		return core.RGB(0xffb648)
	case c.Phase == "planning" || c.Phase == "reviewing":
		return core.RGB(0xb995ff)
	case c.Phase == "building":
		return core.RGB(0x46e3ff)
	}
	return core.RGB(0x8a94aa)
}

// ScreenReport is a comparable snapshot of one scoped assignment, never a terminal subscription.
type ScreenReport struct {
	Source                                      string
	Number, Tasks, Integrated, Running, Blocked int
	Revision, Check                             string
	Files, Added, Removed                       int
	Output                                      [4]string
}

func sanitizeExcerptLine(s string) string {
	var hasCtrl bool
	for i := 0; i < len(s); i++ {
		b := s[i]
		if b >= 0x80 {
			return strings.Map(func(r rune) rune {
				if r < 32 {
					return ' '
				}
				return r
			}, s)
		}
		if b < 32 {
			hasCtrl = true
		}
	}
	if !hasCtrl {
		return s
	}
	var buf [50]byte
	for i := 0; i < len(s); i++ {
		if s[i] < 32 {
			buf[i] = ' '
		} else {
			buf[i] = s[i]
		}
	}
	return string(buf[:len(s)])
}

func TerminalExcerpt(output string) [4]string {
	var lines [4]string
	if len(output) > 2048 {
		output = output[len(output)-2048:]
	}
	slot := 3
	end := len(output)
	for {
		nl := strings.LastIndexByte(output[:end], '\n')
		line := strings.TrimSpace(output[nl+1 : end])
		if line != "" {
			lines[slot] = sanitizeExcerptLine(line[:min(50, len(line))])
			slot--
			if slot < 0 {
				break
			}
		}
		if nl < 0 {
			break
		}
		end = nl
	}
	return lines
}

// Workload contains only public counts. Each task belongs to exactly one department.
type Workload struct {
	Tasks, Integrated, Running, Blocked int
}

// SeatLabels are the localized names of the seat states. The screen fills them because the scene has no locale.
type SeatLabels struct {
	Idle, Working, Thinking, Attention, Error, Celebrating string
}

// AimHints are the localized action labels of the crosshair and the object view. The screen fills them because the scene has no locale.
type AimHints struct {
	Back, StandUp, LiveBoard, Sculpture, Artwork, Board, Seat, Department, Company, Closer string
}

// These events are separate from the non-negative character slots.
const (
	PickStar          = -2
	ToggleAtlas       = -3
	Department        = -4
	ProjectBoard      = -5
	CEOOffice         = -6
	LiftA             = -7
	LiftB             = -8
	LiftReady         = -9
	LiftTransfer      = -10
	LiftDone          = -11
	ToggleCamera      = -12
	ResumeFloor       = -13
	Playtest          = -14
	LiveBoard         = -15
	MeetingTable      = -16
	Library           = -17
	Operations        = -18
	ToggleControlRoom = -19
	EnterStreet       = -20
	EnterOffice       = -21
	LeaveOffice       = -22
)

// MinimapWidth and MinimapHeight are the size of the floor plan in the corner of the office.
const (
	MinimapWidth  = 252
	MinimapHeight = 176
)
