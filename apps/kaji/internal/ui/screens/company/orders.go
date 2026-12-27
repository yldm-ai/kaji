package company

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// FormText is a text of the order form, which lives in the draft of the picked project and department.
type FormText struct {
	Get func() string
	Set func(string)
}

func NewFormText(get func() string, set func(string)) FormText { return FormText{Get: get, Set: set} }

func SignalText(s *core.Signal[string]) FormText { return FormText{s.Get, s.Set} }

// OrderForm exposes the office drafts, choices and validation to an order editor.
type OrderForm struct {
	App  *state.AppState
	Game *state.StudioState

	Company    func() protocol.StudioProfile
	Floors     func() int
	Floor      *core.Signal[int]
	Room       func() StudioRoom
	PickFloor  func(int)
	PickRoom   func(int)
	RoomLead   func(StudioRoom) string
	Continuing func() bool
	StartOver  func()
	Project    *core.Signal[string]

	// ordering is on while Compose writes an order, and aim points it at a project, a department and who leads.
	Ordering *core.Signal[bool]
	Aim      func(project, room string, level int, lead string)
	// blocked says why the order cannot go although it is written, "" when it can.
	Blocked func() string

	Lead      *core.Signal[string]
	Candidate func() protocol.Bot
	LeadName  func() string
	PickLead  func(string)
	Swarm     func() bool // the lead is AGY's own swarm
	Seats     func() int
	SetSeats  func(int)

	Brief, Criteria, Check, DesignCheck, QualityCheck FormText

	Native, Kickoff                    *core.Signal[bool]
	Members, Parallel, Quotas, Budget  FormText
	SwarmHint                          func() string
	CanCycle                           func() bool
	Cycling, Managed, Recruit, Release *core.Signal[bool]
	CycleHint                          func() string
	Objective, CycleBudget, CycleTurns FormText
	TurnMinutes, CheckMinutes, Heads   FormText
	Signals, Rounds, Repairs, Watch    FormText

	Dispatch                                                            func(delivery, enqueue, cycle bool)
	CannotDispatch, CannotDeliver, CannotQueue, CannotSave, CannotCycle func() bool

	Save       func()
	Plans      func() []StudioPlan
	PlanPlace  func(StudioPlan) string
	LoadPlan   func(StudioPlan)
	DeletePlan func(string)
}

// MissionParts are what a mission's detail holds, in the order its page shows them.
type MissionParts struct {
	Story             core.Node
	Facts             []core.Node
	Verdict, Shipping core.Node
	Links, Tools      []core.Node
	Stop              core.Node
}

// Orders is what the mission list and detail read and do.
type Orders struct {
	App          *state.AppState
	Game         *state.StudioState
	Items        func() []protocol.BotItem
	Find         func(string) protocol.BotItem
	Current      func() protocol.BotItem
	Show, Reveal func(protocol.BotItem)
	Department   func(protocol.BotItem) string
	ProjectLabel func(string) string
	Section      *core.Signal[string]
	Revising     *core.Signal[string]
	NewOrder     func()
	Complete     func() bool
	Desk         core.Node
	Form         OrderForm
	// operations is the page of the company's operations, which Team opens.
	Operations func(cx *core.Scope, back func()) core.Node
}

// PracticeProject is the new order's choice of no project: the demo team in its practice folder.
const PracticeProject = "-"

// OrderViews draws a company's orders without mounting a 3D office.
type OrderViews struct {
	Project           func() string
	Floor             *core.Signal[int]
	Staff             *core.Signal[string]
	Current           func() string
	Open              func(string)
	Look              func(cx *core.Scope, app *state.AppState, game *state.StudioState) MissionLook
	Decision          func(cx *core.Scope, app *state.AppState, game *state.StudioState, it protocol.BotItem, blocked bool, revise func()) core.Node
	Revision          func(cx *core.Scope, app *state.AppState, game *state.StudioState, note *core.Signal[string], send, cancel func()) core.Node
	QueueIcon         func(action string) func() *core.SVG
	Stopped           func(cx *core.Scope, app *state.AppState, game *state.StudioState, it protocol.BotItem, revise, resume func()) core.Node
	Asked             func(cx *core.Scope, app *state.AppState, it protocol.BotItem) core.Node
	MissionTeam       func(cx *core.Scope, game *state.StudioState, it protocol.BotItem, names []string, picked int, pick func(int), story core.Node, tools []core.Node) core.Node
	Mission           func(cx *core.Scope, m MissionParts) core.Node
	CompanyOperations func(cx *core.Scope, app *state.AppState, game *state.StudioState, roomName func(string, int) string, find func(string) protocol.BotItem, show func(protocol.BotItem), selected func() protocol.Project, saveDraft func(protocol.StudioFinding) bool, back func()) core.Node
	Task              func(cx *core.Scope, id string, title func() string, toggle func(), line core.Node) core.Node
	Link              func(id string, icon func() *core.SVG, text, value func() string, press func()) core.Node
	Bind              func(*core.Scope, Orders, ControlRoomDeps)
}
