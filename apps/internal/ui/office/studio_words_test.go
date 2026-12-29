package office

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	companydata "github.com/yldm-ai/kaji/apps/internal/ui/screens/company"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fakehost"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestWallSpeaksTheLanguageOfTheApp reads the states of tasks and the use of a model from the big screen of an office in Japanese.
func TestWallSpeaksTheLanguageOfTheApp(t *testing.T) {
	it := deskMission("m1", 0, protocol.BotItemInProgress, protocol.StudioMission{Phase: "building",
		Charges: []protocol.StudioCharge{{Provider: "codex", Model: "gpt", Tokens: 1200}},
		Hires:   []protocol.StudioHire{{Name: "Ann"}, {Name: "Ben"}},
		Tasks:   []protocol.StudioTask{{Title: "One", Status: "running"}, {Title: "Two", Status: "integrated"}}})
	name := func(s string) string { return s }
	room := func(id string, _ int) string { return id }
	var network, models []wallRow
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		network, models = networkRows(cx, []protocol.BotItem{it}, name, room), wallRows(cx, []protocol.BotItem{it}, 3, name, room)
		draw := func(draw func(*core.Drawing, core.Size)) core.Node {
			return core.Canvas{Style: core.Style{FlexGrow: 1, Background: core.RGB(0x071a2f)}, Draw: draw}
		}
		return core.View{Style: core.Style{FlexGrow: 1, Gap: 8}, Children: []core.Node{
			draw(func(d *core.Drawing, size core.Size) {
				drawNetwork(cx, d, size, network, 0, towerMotion{reduced: true}, studioAccounts{})
			}),
			draw(func(d *core.Drawing, size core.Size) { drawWallRows(cx, d, size, models, 0) }),
		}}
	}, nsgotest.Size(900, 800), nsgotest.Environment(core.Environment{Locale: "ja"}))
	app.Settle()
	app.Screenshot("words/wall")
	if len(network) != 3 || network[1].network[3] != "制作中" || network[2].network[3] != "統合済み" {
		t.Errorf("the tasks are %+v", network)
	}
	if len(models) != 1 || !strings.HasSuffix(models[0].detail, "1200 トークン") {
		t.Errorf("the models are %+v", models)
	}
}

// TestFindingsNameTheRoomOfTheirFloor lists a finding about a mission upstairs, where the rooms have other names, and one about none.
func TestFindingsNameTheRoomOfTheirFloor(t *testing.T) {
	up := deskMission("up", 0, protocol.BotItemInProgress, protocol.StudioMission{Phase: "building", Level: 2})
	found := []protocol.StudioFinding{{ItemID: "up", Kind: "working", Title: "Upstairs", Room: "engineering"}, {Kind: "todo", Title: "Below", Room: "engineering"}}
	find := func(id string) protocol.BotItem {
		if id == up.ID {
			return up
		}
		return protocol.BotItem{}
	}
	var upstairs, below string
	a := fakehost.Start(t, func(h *fakehost.Host) {
		h.Always(protocol.MsgStudioOperationsReq, protocol.StudioOperations{Minutes: found})
		h.Always(protocol.MsgStudioReportsReq, []protocol.StudioReport{{Period: "morning", Minutes: found, Jobs: []protocol.StudioProgress{{ItemID: "up", Title: "Upstairs"}}}})
	}, func(cx *core.Scope, s *state.AppState) core.Node {
		game := state.NewStudio(cx, s)
		room := func(id string, level int) string {
			i := slices.IndexFunc(companydata.Rooms, func(r companydata.StudioRoom) bool { return r.ID == id })
			return companydata.StudioFloorRoom(protocol.StudioKindGame, companydata.Rooms[i], level).Title(cx)
		}
		upstairs, below = room("engineering", 2), room("engineering", 0)
		return core.View{Children: []core.Node{
			companyOperations(cx, game, room, find, func(protocol.BotItem) {}, func() protocol.Project { return protocol.Project{} }, func(protocol.StudioFinding) bool { return false }),
			operatingReports(cx, game, room, find, func(string) {}),
		}}
	})
	a.Press("id:studio-ops-open")
	a.WaitFor("id:studio-ops-item-0", 5*time.Second)
	a.Press("id:studio-reports")
	a.WaitFor("id:studio-report-detail", 5*time.Second)
	a.Screenshot("words/rooms")
	if upstairs == below {
		t.Fatalf("both floors call the room %q", below)
	}
	for _, want := range []string{"id:studio-ops-item-0 >> text:/^" + upstairs + " · /", "id:studio-report-detail >> text:/^" + upstairs + " · .*Upstairs/", "id:studio-report-detail >> text:/^" + below + " · .*Below/"} {
		if !a.Exists(want) {
			t.Errorf("nothing shows %s", want)
		}
	}
}
