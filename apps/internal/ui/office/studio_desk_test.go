package office

import (
	"encoding/json"
	"fmt"
	"maps"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/officefloor"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fakehost"
	"github.com/yldm-ai/kaji/packages/protocol"
)

var deskTime = time.Date(2026, 3, 2, 9, 0, 0, 0, time.UTC)

// deskMission is a mission of the project's first team, created after n minutes.
func deskMission(id string, n int, status protocol.BotItemStatus, m protocol.StudioMission) protocol.BotItem {
	at := deskTime.Add(time.Duration(n) * time.Minute)
	m.Room, m.Lead, m.Provider, m.ProjectID = "engineering", "Ken", "codex", "kaji"
	return protocol.BotItem{ID: id, BotID: "ken", WorkspaceID: "w", Title: id, Status: status, CreatedAt: at, UpdatedAt: at, Studio: &m}
}

func swarmMission(id string, n int) protocol.BotItem {
	m := protocol.StudioMission{NativeSwarm: true, Phase: "building", Parallelism: 2}
	for i := range 3 {
		m.Hires = append(m.Hires, protocol.StudioHire{Group: "Development", Role: fmt.Sprintf("dev %d", i), Name: "Dev"})
		m.Tasks = append(m.Tasks, protocol.StudioTask{Title: "part", Status: "running"})
	}
	return deskMission(id, n, protocol.BotItemInProgress, m)
}

// officeApp is the office without its scene.
type officeApp struct {
	*fakehost.App
	floor func() officefloor.Floor
	talk  func(int)
}

// startOffice mounts the office on a host with one mission.
func startOffice(t *testing.T, item protocol.BotItem, ready func(*fakehost.Host), opts ...nsgotest.Option) *officeApp {
	t.Helper()
	o := &officeApp{}
	o.App = fakehost.Start(t, func(h *fakehost.Host) {
		h.Always(protocol.MsgBotListReq, map[string]any{"bots": []protocol.Bot{{ID: "ken", Name: "Ken", Provider: "codex"}}})
		h.Always(protocol.MsgBotItemListReq, map[string]any{"items": []protocol.BotItem{item}})
		if ready != nil {
			ready(h)
		}
	}, func(cx *core.Scope, s *state.AppState) core.Node {
		scene := Scene{View: func(cx *core.Scope, floor func() officefloor.Floor, talk func(int), _ func(string), controls ...core.Node) core.Node {
			o.floor, o.talk = floor, talk
			return core.View{Style: core.Style{FlexGrow: 1}, Children: controls}
		}, Footprints: func(int) [][4]float32 { return nil }}
		return core.View{Style: core.Style{Height: core.Pt(1400)}, Children: []core.Node{StudioGame(cx, s, scene, nil, func() {})}}
	}, opts...)
	o.WaitUntil(10*time.Second, func() bool { return len(o.State.Bots.StudioItems.GetUntracked()) == 1 })
	o.Settle()
	return o
}

func (o *officeApp) openDesk() {
	o.Post(func() { o.talk(officefloor.Department) })
	o.Settle()
}

// push is the host's news about its missions, the first of which is its answer to every list.
func (o *officeApp) push(items ...protocol.BotItem) {
	o.Host.Always(protocol.MsgBotItemListReq, map[string]any{"items": items})
	o.Post(func() { o.State.Bots.StudioItems.Set(items) })
	o.Settle()
}

func (o *officeApp) controls(t *testing.T) []protocol.StudioControl {
	t.Helper()
	var out []protocol.StudioControl
	for _, raw := range o.Host.Got(protocol.MsgStudioControlReq) {
		var req protocol.StudioControl
		if err := json.Unmarshal(raw, &req); err != nil {
			t.Fatal(err)
		}
		out = append(out, req)
	}
	return out
}

// TestNoteOutlivesMissionNews types a note for a planned mission while the host reports progress on it.
func TestNoteOutlivesMissionNews(t *testing.T) {
	queued := deskTime
	item := deskMission("m1", 0, protocol.BotItemPlanned, protocol.StudioMission{Phase: "queued", QueuedAt: &queued})
	var refuse atomic.Bool
	refuse.Store(true)
	o := startOffice(t, item, func(h *fakehost.Host) {
		h.Answer(protocol.MsgStudioControlReq, func(json.RawMessage) (any, string) {
			if refuse.Load() {
				return nil, "the company is closed"
			}
			return item, ""
		})
	})
	o.openDesk()
	o.Type("id:studio-handoff-note", "Keep the old login")
	next := item
	next.WaitReason, next.UpdatedAt = "Waiting for a desk", item.UpdatedAt.Add(time.Minute)
	o.push(next)
	o.WaitFor("text:Waiting for a desk", 5*time.Second)
	if got := o.Find("id:studio-handoff-note").Text; got != "Keep the old login" {
		t.Fatalf("the note reads %q after the host's news", got)
	}
	o.Press("id:studio-send-note")
	o.WaitFor("text:the company is closed", 5*time.Second)
	o.Settle()
	if got := o.Find("id:studio-handoff-note").Text; got != "Keep the old login" {
		t.Fatalf("the refused note reads %q", got)
	}
	refuse.Store(false)
	o.Press("id:studio-send-note")
	o.WaitUntil(5*time.Second, func() bool { return o.Find("id:studio-handoff-note").Text == "" })
	if got := o.controls(t); len(got) != 2 || got[1].Assignment != "Keep the old login" {
		t.Fatalf("sent %+v", got)
	}
}

// TestCheckToRepeatOutlivesMissionNews edits the check of a mission in review while the host reports progress on it.
func TestCheckToRepeatOutlivesMissionNews(t *testing.T) {
	item := deskMission("m1", 0, protocol.BotItemNeedsYou, protocol.StudioMission{Phase: "review", Check: "go test ./...", Evidence: &protocol.StudioEvidence{DurationMS: 1000}})
	o := startOffice(t, item, nil)
	o.openDesk()
	if !o.Exists("id:studio-rerun-command") {
		o.Press("id:studio-view-checks")
	}
	if got := o.Find("id:studio-rerun-command").Text; got != "go test ./..." {
		t.Fatalf("the check reads %q", got)
	}
	o.Clear("id:studio-rerun-command")
	o.Type("id:studio-rerun-command", "go vet ./...")
	next := item
	next.Title, next.UpdatedAt = "Fix the login", item.UpdatedAt.Add(time.Minute)
	o.push(next)
	if got := o.Find("id:studio-rerun-command").Text; got != "go vet ./..." {
		t.Fatalf("the check reads %q after the host's news", got)
	}
}

// TestNextBudgetOutlivesMissionNews types the budget of the next round while the host reports progress on the mission.
func TestNextBudgetOutlivesMissionNews(t *testing.T) {
	item := deskMission("m1", 0, protocol.BotItemNeedsYou, protocol.StudioMission{Phase: "review", Mandate: &protocol.StudioMandate{Objective: "Grow", Round: 1}, Strategy: &protocol.StudioStrategy{Action: "propose", Brief: "Next", Criteria: "Done"}})
	o := startOffice(t, item, nil)
	o.openDesk()
	o.Press("id:studio-strategy")
	o.Type("id:studio-next-budget", "12.5")
	o.Type("id:studio-next-turns", "40")
	next := item
	next.Title, next.UpdatedAt = "Fix the login", item.UpdatedAt.Add(time.Minute)
	o.push(next)
	if budget, turns := o.Find("id:studio-next-budget").Text, o.Find("id:studio-next-turns").Text; budget != "12.5" || turns != "40" {
		t.Fatalf("the budget reads %q and the turns %q after the host's news", budget, turns)
	}
}

// TestRefusedHireStaysInTheForm asks for one more member of a stopped swarm, which the host refuses first and takes then.
func TestRefusedHireStaysInTheForm(t *testing.T) {
	item := swarmMission("m1", 0)
	item.Studio.Phase, item.Status = "stopped", protocol.BotItemNeedsYou
	var refuse atomic.Bool
	refuse.Store(true)
	o := startOffice(t, item, func(h *fakehost.Host) {
		h.Answer(protocol.MsgStudioControlReq, func(json.RawMessage) (any, string) {
			if refuse.Load() {
				return nil, "the company is closed"
			}
			return item, ""
		})
	})
	o.openDesk()
	if !o.Exists("id:studio-manage-0") {
		o.Press("id:studio-view-tasks")
	}
	o.Press("id:studio-manage-0")
	o.Type("id:studio-edit-role", "Tester")
	o.Type("id:studio-edit-title", "Try every button")
	o.Press("id:studio-edit-reinforce")
	o.Press("id:studio-edit-reinforce")
	o.WaitFor("text:the company is closed", 5*time.Second)
	o.Settle()
	if !o.Exists("id:studio-edit-title") {
		t.Fatal("the form closed although the host refused it")
	}
	if got := o.Find("id:studio-edit-title").Text; got != "Try every button" {
		t.Fatalf("the refused form reads %q", got)
	}
	refuse.Store(false)
	// The change is still confirmed, so one press sends it again.
	o.Press("id:studio-edit-reinforce")
	o.WaitForGone("id:studio-edit-title", 5*time.Second)
}

// TestAnotherMissionClosesTheWing has a second swarm arrive while the wing of the first is open.
func TestAnotherMissionClosesTheWing(t *testing.T) {
	first := swarmMission("m1", 0)
	o := startOffice(t, first, nil)
	o.openDesk()
	if !o.Exists("id:studio-swarm-office") {
		o.Press("id:studio-view-tasks")
	}
	o.Press("id:studio-swarm-office")
	o.Settle()
	if got := o.floor().Wing; got != 1 {
		t.Fatalf("wing %d is open", got)
	}
	o.push(swarmMission("m2", 5), first)
	if got := o.floor().Wing; got != 0 {
		t.Fatalf("wing %d opened for the second mission by itself", got)
	}
}

// TestTheWingNamesItsFloor opens the wing of a swarm that works on another floor than the second.
func TestTheWingNamesItsFloor(t *testing.T) {
	mission := swarmMission("m1", 0)
	mission.Studio.Level = 3
	o := startOffice(t, mission, nil)
	o.openDesk()
	if !o.Exists("id:studio-swarm-office") {
		o.Press("id:studio-view-tasks")
	}
	o.Press("id:studio-swarm-office")
	o.WaitFor("id:studio-wing-back", 5*time.Second)
	if !o.Exists("text:/^4F · /") {
		t.Errorf("the wing on the fourth floor says %q", o.Texts())
	}
}

// TestReportsAfterAReconnect asks for the reports on a connection that goes before the host answers, and again on the next one.
func TestReportsAfterAReconnect(t *testing.T) {
	asked := make(chan struct{}, 8)
	release := make(chan struct{})
	a := fakehost.Start(t, func(h *fakehost.Host) {
		h.Answer(protocol.MsgStudioReportsReq, func(json.RawMessage) (any, string) {
			asked <- struct{}{}
			<-release
			return []protocol.StudioReport{}, ""
		})
	}, func(cx *core.Scope, s *state.AppState) core.Node {
		return operatingReports(cx, state.NewStudio(cx, s), func(id string, _ int) string { return id }, func(string) protocol.BotItem { return protocol.BotItem{} }, func(string) {})
	})
	a.Press("id:studio-reports")
	<-asked
	before := a.State.ConnGen.GetUntracked()
	a.Post(a.State.Reconnect)
	a.WaitUntil(10*time.Second, func() bool {
		return a.State.ConnGen.GetUntracked() != before && a.State.ConnStatus.GetUntracked() == "connected"
	})
	close(release)
	a.Settle()
	a.WaitUntil(20*time.Second, func() bool {
		if !a.Exists("id:studio-report-detail") {
			a.Press("id:studio-reports")
		}
		return a.Exists("id:studio-report-detail")
	})
}

// TestRaiseTakesOnlyValidNumbers types limits that the host would not take for a mission that ran out of its budget.
func TestRaiseTakesOnlyValidNumbers(t *testing.T) {
	item := swarmMission("m1", 0)
	item.Studio.Phase, item.Status = "stopped", protocol.BotItemNeedsYou
	item.Studio.BudgetUSD, item.Studio.PriorUSD = 5, 5
	o := startOffice(t, item, func(h *fakehost.Host) { h.Always(protocol.MsgStudioControlReq, item) })
	o.openDesk()
	o.Type("id:studio-raise", "12.5")
	o.Type("id:studio-raise-turns", "4o")
	if o.Enabled("id:studio-fund") {
		o.Press("id:studio-fund")
		o.WaitUntil(5*time.Second, func() bool { return len(o.controls(t)) > 0 })
		t.Fatalf("with the turns 4o the host was sent %+v", o.controls(t))
	}
	o.Clear("id:studio-raise-turns")
	o.Type("id:studio-raise-turns", "40")
	o.Press("id:studio-fund")
	o.WaitUntil(5*time.Second, func() bool { return len(o.controls(t)) > 0 })
	if got := o.controls(t)[0]; got.BudgetUSD != 12.5 || got.MaxTurns != 40 {
		t.Fatalf("sent %+v", got)
	}
}

// TestTodayEndsAtMidnight leaves the office open over midnight without news from the host.
func TestTodayEndsAtMidnight(t *testing.T) {
	y, m, d := time.Now().Date()
	noon := time.Date(y, m, d, 12, 0, 0, 0, time.Local)
	item := deskMission("m1", 0, protocol.BotItemClosed, protocol.StudioMission{Phase: "review"})
	item.UpdatedAt = noon
	o := startOffice(t, item, nil)
	o.Clock.SetWallTime(noon)
	o.FastForward(time.Minute)
	o.Press("id:studio-company")
	accepted := func() string { return o.Find("id:studio-today").Props.Label }
	if got := accepted(); !strings.HasSuffix(got, " 1") {
		t.Fatalf("on the day of the work the office shows %q", got)
	}
	o.FastForward(13 * time.Hour)
	if got := accepted(); !strings.HasSuffix(got, " 0") {
		t.Fatalf("on the next day the office shows %q", got)
	}
}

// An order that was written and not sent is there again in its department after the app was closed, and gone once it was sent.
func TestOfficeKeepsAnUnsentOrder(t *testing.T) {
	const brief = "Plan the summer sale"
	storage := map[string]string{}
	open := func() *officeApp {
		o := startOffice(t, deskMission("m", 0, protocol.BotItemInProgress, protocol.StudioMission{Phase: "building"}), nil, nsgotest.Storage(maps.Clone(storage)))
		// The mission sits in another room, so the meeting room has a form for a new order.
		o.Post(func() { o.talk(officefloor.MeetingTable) })
		o.WaitFor("id:studio-brief", 5*time.Second)
		return o
	}
	kept := func(o *officeApp) string {
		text, _ := o.Storage().GetItem("kaji.composerDrafts")
		storage["kaji.composerDrafts"] = text
		return text
	}
	o := open()
	o.Type("id:studio-brief", brief)
	o.WaitUntil(5*time.Second, func() bool { return strings.Contains(kept(o), brief) })

	o = open()
	if got := o.Find("id:studio-brief").Text; got != brief {
		t.Fatalf("the order reads %q after the app was closed, want %q", got, brief)
	}
	o.Clear("id:studio-brief")
	o.WaitUntil(5*time.Second, func() bool { return !strings.Contains(kept(o), brief) })
	if got := open().Find("id:studio-brief").Text; got != "" {
		t.Fatalf("an order that was taken away is back: %q", got)
	}
}

// stoppedSwarm is a swarm that ran out of its budget, in a workspace of its own.
func stoppedSwarm(id string, n int) protocol.BotItem {
	item := swarmMission(id, n)
	item.WorkspaceID = "w-" + id
	item.Studio.Phase, item.Status = "stopped", protocol.BotItemNeedsYou
	item.Studio.BudgetUSD, item.Studio.PriorUSD = 5, 5
	return item
}

// openMission opens a mission from the board.
func (o *officeApp) openMission(t *testing.T, id string) {
	t.Helper()
	o.Post(func() { o.talk(officefloor.ProjectBoard) })
	o.WaitFor("id:studio-item-"+id, 5*time.Second)
	o.Press("id:studio-item-" + id)
	o.Settle()
}

// TestRaisedLimitsBelongToTheirMission types new limits for one stopped mission and looks at another one.
func TestRaisedLimitsBelongToTheirMission(t *testing.T) {
	first, second := stoppedSwarm("m1", 0), stoppedSwarm("m2", 5)
	o := startOffice(t, first, nil)
	o.push(first, second)
	o.openMission(t, "m1")
	o.Type("id:studio-raise", "12.5")
	o.Type("id:studio-raise-turns", "40")
	limits := func() [2]string {
		return [2]string{o.Find("id:studio-raise").Text, o.Find("id:studio-raise-turns").Text}
	}
	o.openMission(t, "m2")
	if got := limits(); got != [2]string{} {
		t.Errorf("the second mission shows the limits %q of the first", got)
	}
	o.openMission(t, "m1")
	if got := limits(); got != [2]string{"12.5", "40"} {
		t.Errorf("the first mission shows the limits %q", got)
	}
}

// TestHireFormBelongsToItsMission fills in the form for a new member of one swarm and opens the form of another.
func TestHireFormBelongsToItsMission(t *testing.T) {
	first, second := stoppedSwarm("m1", 0), stoppedSwarm("m2", 5)
	o := startOffice(t, first, func(h *fakehost.Host) { h.Always(protocol.MsgStudioControlReq, second) })
	o.push(first, second)
	form := func(id string) {
		o.openMission(t, id)
		if !o.Exists("id:studio-manage-0") && !o.Exists("id:studio-edit-title") {
			o.Press("id:studio-view-tasks")
		}
		if !o.Exists("id:studio-edit-title") {
			o.Press("id:studio-manage-0")
		}
	}
	form("m1")
	o.Type("id:studio-edit-title", "Try every button")
	form("m2")
	if got := o.Find("id:studio-edit-title").Text; got != "" {
		t.Errorf("the second mission shows the assignment %q of the first", got)
	}
	o.Type("id:studio-edit-title", "Write the manual")
	form("m1")
	if got := o.Find("id:studio-edit-title").Text; got != "Try every button" {
		t.Errorf("the assignment of the first mission reads %q", got)
	}
	// The first press asks to confirm, and holds for this mission only.
	o.Press("id:studio-edit-reinforce")
	form("m2")
	o.Press("id:studio-edit-reinforce")
	o.Settle()
	if got := o.controls(t); len(got) != 0 {
		t.Errorf("one press hired somebody: %+v", got)
	}
}

// TestProjectCommandBelongsToItsOrder writes an objective and a command for one project and starts an order for another.
func TestProjectCommandBelongsToItsOrder(t *testing.T) {
	o := startOffice(t, deskMission("m1", 0, protocol.BotItemInProgress, protocol.StudioMission{Phase: "building"}), nil)
	o.Post(func() {
		o.State.Projects.Set([]protocol.Project{{ID: "kaji", Name: "kaji", Path: "/kaji", IsGitRepo: true}, {ID: "shop", Name: "shop", Path: "/shop", IsGitRepo: true}})
	})
	o.openDesk()
	o.Press("id:studio-map")
	o.Press("id:studio-room-product")
	o.WaitFor("id:studio-brief", 5*time.Second)
	pick := func(id string) {
		o.Press("id:studio-project")
		o.WaitFor("id:studio-project-"+id, 5*time.Second)
		o.Press("id:studio-project-" + id)
		o.Settle()
	}
	pick("kaji")
	o.Press("id:studio-cycle")
	o.Press("id:studio-managed")
	o.Type("id:studio-objective", "Make the launch repeatable")
	o.Type("id:studio-signals", "gh issue list")
	texts := func() [2]string {
		return [2]string{o.Find("id:studio-objective").Text, o.Find("id:studio-signals").Text}
	}
	pick("shop")
	if got := texts(); got != [2]string{} {
		t.Errorf("the order for the second project shows %q", got)
	}
	pick("kaji")
	if got := texts(); got != [2]string{"Make the launch repeatable", "gh issue list"} {
		t.Errorf("the order for the first project shows %q", got)
	}
}
