package office

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	companydata "github.com/yldm-ai/kaji/apps/internal/ui/screens/company"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fakehost"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestAnotherEmployeesCardStartsAtItsTop scrolls the card of one employee in a low window and chooses another one.
func TestAnotherEmployeesCardStartsAtItsTop(t *testing.T) {
	var d companydata.ControlRoomDeps
	var game *state.StudioState
	var desk *companydata.ControlDesk
	mission := func(id, lead, room string) protocol.BotItem {
		return protocol.BotItem{ID: id, BotID: lead, WorkspaceID: "w", Title: id, Status: protocol.BotItemInProgress, CreatedAt: deskTime, UpdatedAt: deskTime, Studio: &protocol.StudioMission{Phase: "building", Lead: lead, Room: room}}
	}
	r := fakehost.Start(t, func(h *fakehost.Host) {
		h.Always(protocol.MsgBotListReq, map[string]any{"bots": []protocol.Bot{{ID: "ken", Name: "ken", Provider: "codex"}, {ID: "mia", Name: "mia", Provider: "codex"}}})
		h.Always(protocol.MsgBotItemListReq, map[string]any{"items": []protocol.BotItem{mission("m1", "ken", "engineering"), mission("m2", "mia", "design")}})
		h.Always(protocol.MsgStudioStaffReq, []protocol.StudioEmployee{{ID: "ken", Name: "ken", Room: "engineering"}, {ID: "mia", Name: "mia", Room: "design"}})
	}, func(cx *core.Scope, s *state.AppState) core.Node {
		game = state.NewStudio(cx, s)
		d = companydata.ControlRoomDeps{
			App: s, Game: game, Kind: func() string { return "" }, Items: game.Items, Bots: s.Bots.Bots.Get,
			Floors: func() int { return 1 }, FloorIndex: core.NewSignal(cx, 0), House: core.NewPersisted(cx, "test.floors", companydata.OfficeFloors{}, core.PersistOptions{}),
			Find:      func(string) protocol.BotItem { return protocol.BotItem{} },
			RoomName:  func(room string, _ int) string { return room },
			ProjectID: func() string { return "" }, SeatCount: func() int { return 4 },
			SelectedID: core.NewSignal(cx, ""), FocusRoom: core.NewSignal(cx, ""), FocusSeat: core.NewSignal(cx, -1),
			EmitBeam:       func(string, string, int, string) {},
			ExitControl:    func() {},
			DefaultStarter: func(string, int) protocol.BotCreateRequest { return protocol.BotCreateRequest{} },
		}
		desk = companydata.NewControlDesk(cx, d)
		return studioControlRoomOverlay(cx, d)
	}, nsgotest.Size(1280, 340))
	r.WaitUntil(10*time.Second, func() bool {
		return game.Ready.GetUntracked() && game.StaffRead.GetUntracked() && len(r.State.Bots.Bots.GetUntracked()) == 2
	})
	r.Settle()
	var people []string
	for _, e := range desk.Roster() {
		people = append(people, e.ID)
	}
	if len(people) < 2 {
		t.Fatalf("the roster has %v", people)
	}
	card := func(id string) string {
		r.Post(func() { d.SelectedID.Set(id) })
		r.WaitFor("id:studio-ctrl-card-"+id, 5*time.Second)
		r.Settle()
		return "id:studio-ctrl-card-" + id
	}
	first := card(people[0])
	r.ScrollTo(first, core.Point{Y: 60})
	r.Settle()
	if y := r.Find(first).Offset.Y; y < 20 {
		t.Fatalf("the card scrolled only %v", y)
	}
	if y := r.Find(card(people[1])).Offset.Y; y > 1 {
		t.Errorf("the other employee's card opens %v down", y)
	}
}
