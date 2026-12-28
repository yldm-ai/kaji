package orders

import (
	"maps"
	"slices"
	"strconv"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone/navigation"
	companydata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/screens/company"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func equalStudioEmployeePtr(a, b *protocol.StudioEmployee) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.Level == b.Level &&
		a.Upper == b.Upper &&
		a.Provider == b.Provider &&
		a.Model == b.Model &&
		a.ID == b.ID &&
		a.Name == b.Name &&
		a.Room == b.Room &&
		a.Skill == b.Skill &&
		a.Seat == b.Seat &&
		a.Look == b.Look &&
		a.OffDuty == b.OffDuty &&
		companydata.EqualTime(a.HiredAt, b.HiredAt) &&
		companydata.EqualTime(a.UpdatedAt, b.UpdatedAt)
}

func equalControlEmployee(a, b companydata.ControlEmployee) bool {
	return a.ID == b.ID &&
		a.EmployeeID == b.EmployeeID &&
		a.BotID == b.BotID &&
		a.SessionID == b.SessionID &&
		a.MissionID == b.MissionID &&
		a.Name == b.Name &&
		a.Role == b.Role &&
		a.Level == b.Level &&
		a.Room == b.Room &&
		a.Seat == b.Seat &&
		a.Status == b.Status &&
		a.TaskLabel == b.TaskLabel &&
		a.WaitReason == b.WaitReason &&
		a.Standalone == b.Standalone &&
		a.OffDuty == b.OffDuty &&
		a.HasMission == b.HasMission &&
		a.MissionPhase == b.MissionPhase &&
		a.MissionStatus == b.MissionStatus &&
		a.MissionCheck == b.MissionCheck &&
		a.SpokenFor == b.SpokenFor &&
		equalStudioEmployeePtr(a.StaffRecord, b.StaffRecord) &&
		slices.EqualFunc(a.Permissions, b.Permissions, workspace.EqualPermissionRequest) &&
		slices.EqualFunc(a.Questions, b.Questions, workspace.EqualQuestionRequest)
}

func equalControlEmployees(a, b []companydata.ControlEmployee) bool {
	return slices.EqualFunc(a, b, equalControlEmployee)
}

func equalControlEmployeeMap(a, b map[string]companydata.ControlEmployee) bool {
	return maps.EqualFunc(a, b, equalControlEmployee)
}

const PracticeProject = companydata.PracticeProject

// ControlPhone is the company's roster for the phone: a page for one employee, and the sheet of a new order.
type ControlPhone struct {
	*companydata.ControlDesk
	cx      *core.Scope
	app     *state.AppState
	project *core.Signal[string]
	// now is the roster on the floors in scope.
	Now  func() []companydata.ControlEmployee
	ByID func() map[string]companydata.ControlEmployee
}

// NewControlPhone is the company's roster and orders for the phone's pages. It lives as long as the shell shows its host, so the pages keep what was typed.
func NewControlPhone(cx *core.Scope, deps companydata.ControlRoomDeps, project *core.Signal[string]) *ControlPhone {
	c := &ControlPhone{
		ControlDesk: companydata.NewControlDesk(cx, deps), cx: cx, app: deps.App, project: project,
	}
	c.Now = core.NewMemoFunc(cx, func() []companydata.ControlEmployee {
		return companydata.SpeakForOrders(c.Roster(), func(id string) string {
			if it := deps.Find(id); it.Studio != nil {
				return it.Studio.Lead
			}
			return ""
		})
	}, equalControlEmployees).Get
	c.ByID = core.NewMemoFunc(cx, func() map[string]companydata.ControlEmployee {
		now := c.Now()
		out := make(map[string]companydata.ControlEmployee, len(now))
		for i := range now {
			out[now[i].ID] = now[i]
		}
		return out
	}, equalControlEmployeeMap).Get

	// An employee who left the roster closes their page.
	staff := navigation.Of(c.app.Shell).StaffID
	cx.Effect(func() {
		id := staff.Get()
		if _, workspace := state.ContactWorkspace(id); id != "" && !workspace && deps.Game.Ready.Get() && deps.Game.StaffRead.Get() {
			if _, ok := c.ByID()[id]; !ok {
				cx.Untrack(func() { staff.Set("") })
			}
		}
	})
	return c
}

func (c *ControlPhone) online() bool { return phone.Online(c.app) }

// department is where e sits: the room, with its floor in a company that has more than one.
func (c *ControlPhone) department(e companydata.ControlEmployee) string {
	if e.Standalone {
		return locales.StudioControlStandalone(c.cx)
	}
	return c.Place(e.Room, e.Level)
}

func (c *ControlPhone) Place(room string, level int) string {
	name := c.Deps.RoomName(room, level)
	if c.Deps.Floors() > 1 {
		return strconv.Itoa(level+1) + "F · " + name
	}
	return name
}

func (c *ControlPhone) Control(e companydata.ControlEmployee, action string) {
	it := c.Deps.Find(e.MissionID)
	if it.ID == "" || !c.online() {
		return
	}
	check := ""
	if action == "recheck" {
		check = e.MissionCheck
	}
	c.cx.PlayHaptic(core.HapticLight)
	c.Deps.Game.Control(it, action, check)
}

func (c *ControlPhone) Stop(e companydata.ControlEmployee) {
	if !c.online() {
		return
	}
	if e.SessionID != "" {
		c.cx.PlayHaptic(core.HapticLight)
		c.app.Bots.StopSession(e.SessionID)
		return
	}
	c.Control(e, "stop")
}
