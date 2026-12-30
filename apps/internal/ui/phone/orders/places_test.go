//go:build !js

package orders

import (
	"fmt"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	companydata "github.com/yldm-ai/kaji/apps/internal/ui/screens/company"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fakehost"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestAnotherPartOfAMissionStartsAtItsTop goes from far down a mission to its tasks.
func TestAnotherPartOfAMissionStartsAtItsTop(t *testing.T) {
	var section *core.Signal[string]
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st := state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1/ws", SkipFirstRun: true})
		section = core.NewSignal(cx, "")
		return orderPage(cx, OrdersPage(companydata.Orders{App: st, Section: section, Current: func() protocol.BotItem { return protocol.BotItem{} }, Desk: core.View{Style: core.Style{Height: core.Pt(4000)}}}), func() {})
	}, nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone))
	app.ScrollTo("id:studio-order-page", core.Point{Y: 900})
	app.Settle()
	app.Post(func() { section.Set("tasks") })
	app.Settle()
	if y := app.Find("id:studio-order-page").Offset.Y; y > 1 {
		t.Errorf("the tasks open %v down", y)
	}
}

// TestAnotherPartOfOperationsStartsAtItsTop goes from the end of the overview, on a phone on its side, to the library.
func TestAnotherPartOfOperationsStartsAtItsTop(t *testing.T) {
	r := fakehost.Start(t, func(h *fakehost.Host) {
		var known []protocol.StudioFinding
		for i := range 40 {
			known = append(known, protocol.StudioFinding{Kind: "feedback", Title: fmt.Sprintf("Lesson %d", i), Detail: "Kept"})
		}
		h.Always(protocol.MsgStudioOperationsReq, protocol.StudioOperations{Knowledge: known})
	}, func(cx *core.Scope, s *state.AppState) core.Node {
		none := func(string) protocol.BotItem { return protocol.BotItem{} }
		return CompanyOperationsPhone(cx, s, state.NewStudio(cx, s), func(room string, _ int) string { return room }, none, func(protocol.BotItem) {}, func() protocol.Project { return protocol.Project{} }, func(protocol.StudioFinding) bool { return false }, func() {})
	}, nsgotest.Size(844, 300), nsgotest.Idiom(core.IdiomPhone))
	r.WaitUntil(5*time.Second, func() bool { return r.State.ConnStatus.GetUntracked() == "connected" })
	r.Settle()
	// The page asked before the host was there.
	r.Press("id:studio-ops-refresh")
	r.WaitFor("id:studio-ops-2", 5*time.Second)
	r.ScrollTo("id:studio-ops-panel", core.Point{Y: 120})
	r.Settle()
	if y := r.Find("id:studio-ops-panel").Offset.Y; y < 100 {
		t.Fatalf("the overview scrolled only %v", y)
	}
	r.Press("id:studio-ops-2")
	r.WaitFor("text:Lesson 0", 5*time.Second)
	r.Settle()
	if y := r.Find("id:studio-ops-panel").Offset.Y; y > 1 {
		t.Errorf("the library opens %v down", y)
	}
}

func TestMeetingOnlyClosesItsOriginalDraft(t *testing.T) {
	cx := core.NewRoot(core.RootOptions{})
	w := &WorkCompose{To: core.NewSignal(cx, WorkTo{Key: WorkAll}), All: core.NewSignal(cx, "brief")}
	if !w.sameMeeting(0, "brief") {
		t.Fatal("unchanged meeting is no longer current")
	}
	w.All.Set("new instructions")
	if w.sameMeeting(0, "brief") {
		t.Fatal("late meeting closed newer instructions")
	}
	w.All.Set("brief")
	w.To.Set(WorkAgent("codex"))
	if w.sameMeeting(0, "brief") {
		t.Fatal("late meeting closed another recipient")
	}
	w.To.Set(WorkTo{Key: WorkAll})
	w.generation++
	if w.sameMeeting(0, "brief") {
		t.Fatal("late meeting closed a reopened composer")
	}
}
