//go:build !js

package spaces

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone/navigation"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func startSpacesOf(t *testing.T, nested bool, list ...protocol.Workspace) (*nsgotest.App, *state.AppState) {
	t.Helper()
	var s *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		cx.Effect(func() {
			if s.ConnStatus.Get() != "connected" {
				cx.Untrack(func() { s.ConnStatus.Set("connected") })
			}
		})
		navigation.Mount(s)
		navigation.Of(s.Shell).SelectMobileTab(navigation.MobileTabSpaces)
		s.Projects.Set([]protocol.Project{{ID: "kaji", Name: "kaji"}})
		s.Workspaces.Set(list)
		s.Shell.SidebarNested.Set(nested)
		return core.View{Style: phone.Fill, Children: []core.Node{PhoneView(cx, s)}}
	}, nsgotest.Size(390, 700), nsgotest.Idiom(core.IdiomPhone))
	app.Settle()
	return app, s
}

func spaceOf(id, parent string, archived bool) protocol.Workspace {
	return protocol.Workspace{ID: id, Title: "Talk " + id, ProjectID: "kaji", ParentWorkspaceID: parent, Archived: archived, CreatedAt: time.Now(), UpdatedAt: time.Now()}
}

// TestPhoneSpacesArchiveHasNoNewSession goes to the archive of a project and back: only the live list starts conversations.
func TestPhoneSpacesArchiveHasNoNewSession(t *testing.T) {
	app, _ := startSpacesOf(t, false, spaceOf("a", "", false), spaceOf("old", "", true))
	const add = "id:spaces-new-kaji"
	for i, step := range []struct {
		chip, row string
		starts    bool
	}{{"", "a", true}, {"archived", "old", false}, {"all", "a", true}} {
		if step.chip != "" {
			app.Press("id:spaces-view-" + step.chip)
			app.Settle()
		}
		if !app.Exists("id:ws-row-" + step.row) {
			t.Fatalf("step %d: %s is not listed", i, step.row)
		}
		if app.Exists(add) != step.starts {
			t.Errorf("step %d (%q): the project's button to start a conversation shows: %v, want %v", i, step.chip, !step.starts, step.starts)
		}
	}
}

// TestPhoneSpacesNestAsSoonAsChosen turns nesting on and off while the list shows.
func TestPhoneSpacesNestAsSoonAsChosen(t *testing.T) {
	app, s := startSpacesOf(t, false, spaceOf("a", "", false), spaceOf("b", "a", false))
	inset := func() core.Points {
		return app.Find("id:ws-row-b >> text:Talk b").WindowFrame().Origin.X - app.Find("id:ws-row-a >> text:Talk a").WindowFrame().Origin.X
	}
	for i, on := range []bool{false, true, false} {
		app.Post(func() { s.Shell.SidebarNested.Set(on) })
		app.Settle()
		if got := inset(); (got > 1) != on {
			t.Errorf("step %d: nested %v, and b stands %v further in than a", i, on, got)
		}
	}
}

// TestPhoneSpacesOtherViewEndsChoosing begins to choose workspaces and opens the archive, whose rows open again on a tap.
func TestPhoneSpacesOtherViewEndsChoosing(t *testing.T) {
	app, _ := startSpacesOf(t, false, spaceOf("a", "", false), spaceOf("old", "", true))
	app.Press("id:sidebar-options")
	app.WaitFor("id:spaces-select", 3*time.Second)
	app.Press("id:spaces-select")
	app.WaitFor("id:sidebar-selection-bar", 3*time.Second)
	app.Settle()
	app.Press("id:spaces-view-archived")
	app.Settle()
	if app.Exists("id:sidebar-selection-bar") {
		t.Error("the archive still chooses rows")
	}
}
