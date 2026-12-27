//go:build !js

package company

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fakehost"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// startControlDesk is the desk of a company of four: Ken and Mia lead a mission each, whose sessions have not started, and Ada and Leo have nothing to do. The host refuses requests of type refused.
func startControlDesk(t *testing.T, refused string) (*fakehost.App, *ControlDesk) {
	t.Helper()
	now := time.Now()
	var staff []protocol.StudioEmployee
	var bots []protocol.Bot
	for i, id := range []string{"ken", "mia", "ada", "leo"} {
		staff = append(staff, protocol.StudioEmployee{ID: id, Name: id, Room: []string{"engineering", "design", "product", "ops"}[i]})
		bots = append(bots, protocol.Bot{ID: id, Name: id, Provider: "codex"})
	}
	mission := func(id, lead, room string) protocol.BotItem {
		return protocol.BotItem{ID: id, BotID: lead, WorkspaceID: "w", Title: id, Status: protocol.BotItemInProgress, CreatedAt: now, UpdatedAt: now, Studio: &protocol.StudioMission{Phase: "building", Lead: lead, Room: room}}
	}
	var d *ControlDesk
	var game *state.StudioState
	r := fakehost.Start(t, func(h *fakehost.Host) {
		h.Always(protocol.MsgBotListReq, map[string]any{"bots": bots})
		h.Always(protocol.MsgBotItemListReq, map[string]any{"items": []protocol.BotItem{mission("m1", "ken", "engineering"), mission("m2", "mia", "design")}})
		h.Always(protocol.MsgStudioStaffReq, staff)
		h.Always(protocol.MsgStudioControlReq, mission("m1", "ken", "engineering"))
		if refused != "" {
			h.Answer(refused, func(json.RawMessage) (any, string) { return nil, "the company is closed" })
		}
	}, func(cx *core.Scope, s *state.AppState) core.Node {
		game = state.NewStudio(cx, s)
		d = NewControlDesk(cx, ControlRoomDeps{
			App: s, Game: game, Items: game.Items, Bots: s.Bots.Bots.Get,
			Floors: func() int { return 1 }, FloorIndex: core.NewSignal(cx, 0), House: core.NewPersisted(cx, "test.floors", OfficeFloors{}, core.PersistOptions{}),
			Find: func(id string) protocol.BotItem {
				items := core.Untracked(cx, game.Items)
				if i := slices.IndexFunc(items, func(it protocol.BotItem) bool { return it.ID == id }); i >= 0 {
					return items[i]
				}
				return protocol.BotItem{}
			},
			ProjectID: func() string { return "" }, SeatCount: func() int { return 4 },
			SelectedID: core.NewSignal(cx, ""), FocusRoom: core.NewSignal(cx, ""), FocusSeat: core.NewSignal(cx, -1),
			EmitBeam:       func(string, string, int, string) {},
			DefaultStarter: func(string, int) protocol.BotCreateRequest { return protocol.BotCreateRequest{} },
		})
		return core.View{}
	})
	r.WaitUntil(10*time.Second, func() bool {
		return game.Ready.GetUntracked() && game.StaffRead.GetUntracked() && len(r.State.Bots.Bots.GetUntracked()) == len(bots)
	})
	r.Settle()
	return r, d
}

func (d *ControlDesk) employee(t *testing.T, id string) ControlEmployee {
	t.Helper()
	for _, e := range d.Roster() {
		if e.EmployeeID == id {
			return e
		}
	}
	t.Fatalf("%s is not on the roster", id)
	return ControlEmployee{}
}

// TestBroadcastReachesEveryMission sends one text to two missions at once.
func TestBroadcastReachesEveryMission(t *testing.T) {
	r, d := startControlDesk(t, "")
	d.BroadcastText.Set("Ship on Friday")
	d.SendBroadcast(false)
	r.WaitUntil(5*time.Second, func() bool { return len(r.Host.Got(protocol.MsgStudioControlReq)) == 2 })
	seen := map[string]bool{}
	for _, raw := range r.Host.Got(protocol.MsgStudioControlReq) {
		var req protocol.StudioControl
		if err := json.Unmarshal(raw, &req); err != nil || req.Assignment != "Ship on Friday" {
			t.Fatalf("sent %+v, %v", req, err)
		}
		seen[req.ItemID] = true
	}
	if !seen["m1"] || !seen["m2"] {
		t.Fatalf("the text went to %v", seen)
	}
}

// TestRefusedCommandsComeBack writes to Ken, whose mission gets a note, and to Ada, who gets an order, and the host takes neither.
func TestRefusedCommandsComeBack(t *testing.T) {
	for _, c := range []struct{ to, kind string }{{"ken", protocol.MsgStudioControlReq}, {"ada", protocol.MsgStudioOrderReq}} {
		t.Run(c.to, func(t *testing.T) {
			r, d := startControlDesk(t, c.kind)
			emp := d.employee(t, c.to)
			d.SelectEmployee(emp)
			d.commandText.Set("Fix the login")
			d.sendInlineCommand(emp)
			r.WaitFor("text:the company is closed", 5*time.Second)
			r.Settle()
			if got := d.commandText.GetUntracked(); got != "Fix the login" {
				t.Errorf("the field holds %q", got)
			}
			if r.Exists("text:Command sent") {
				t.Error("the app says that what the host refused was sent")
			}
		})
	}
}

// TestCommandStaysWithItsEmployee types for Ken and then chooses Mia.
func TestCommandStaysWithItsEmployee(t *testing.T) {
	_, d := startControlDesk(t, "")
	d.SelectEmployee(d.employee(t, "ken"))
	d.commandText.Set("Fix the login")
	d.SelectEmployee(d.employee(t, "ken"))
	if got := d.commandText.GetUntracked(); got != "Fix the login" {
		t.Errorf("choosing Ken again left %q", got)
	}
	d.SelectEmployee(d.employee(t, "mia"))
	if got := d.commandText.GetUntracked(); got != "" {
		t.Errorf("Mia is about to get %q", got)
	}
}
