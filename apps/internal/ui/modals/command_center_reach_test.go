package modals

import (
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fakehost"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestTheFileSearchNamesWhatItLacks opens the search for files with no workspace to search in, and then with one but no words.
func TestTheFileSearchNamesWhatItLacks(t *testing.T) {
	r := fakehost.Start(t, nil, func(cx *core.Scope, s *state.AppState) core.Node {
		return commandCenter(cx, s, func(string) bool { return false })
	})
	r.State.Shell.CommandFilesOnly.Set(true)
	r.State.CommandOpen.Set(true)
	r.WaitFor("id:command-center-palette >> text:Open a workspace to search its files.", 5*time.Second)
	r.State.SelectedWorkspaceID.Set("w")
	r.WaitFor("id:command-center-palette >> text:Type to search across the workspace.", 5*time.Second)
	r.Type("id:command-center-palette >> role:textbox", "nothing like this")
	r.WaitFor("id:command-center-palette >> text:No results found.", 5*time.Second)
}

// TestThePaletteDimsWhatHasNothingToActOn opens the command center on Home, where no workspace shows its files, its panes or a session.
func TestThePaletteDimsWhatHasNothingToActOn(t *testing.T) {
	ui, app, rows := paletteRows(t)
	ids := []string{"action:toggle-explorer", "action:context-window", "shortcut:pane.find", "shortcut:attention.focus", "shortcut:file.save", "shortcut:session.interrupt", "shortcut:workspace.pin", "shortcut:workspace.terminal.new"}
	check := func(where string, want bool) {
		t.Helper()
		items, _ := rows()
		for _, id := range ids {
			i := slices.IndexFunc(items, func(it base.CommandItem) bool { return it.ID == id })
			if i < 0 || items[i].Disabled != want {
				t.Errorf("%s: %s has row %d, want one with disabled %t", where, id, i, want)
			}
		}
	}
	ui.Post(func() {
		app.ActiveNav.Set(state.NavHome)
		app.SelectedWorkspaceID.Set("")
		app.SelectedSessionID.Set("")
	})
	ui.Settle()
	check("Home", true)
	ui.Post(func() {
		app.Sessions.Set([]protocol.SessionSnapshot{{ID: "session-1", WorkspaceID: "ws-1", Status: protocol.SessionStatusRunning, PendingPermissions: []protocol.SessionPermissionRequest{{ID: "p-1", SessionID: "session-1", ToolName: "Bash"}}}})
		app.OpenFilePath.Set("README.md")
		app.ActiveNav.Set(state.NavWorkspace)
		app.SelectedWorkspaceID.Set("ws-1")
		app.SelectedSessionID.Set("session-1")
		app.ActivePane.Set(state.PaneEditor)
	})
	ui.Settle()
	check("workspace", false)
	ui.Post(func() { app.ActivePane.Set(state.PaneChat) })
	ui.Settle()
	ids = []string{"action:toggle-explorer", "action:context-window", "action:session-split", "shortcut:pane.find", "shortcut:attention.focus", "shortcut:session.interrupt"}
	check("chat", false)
	ids = []string{"shortcut:file.save"}
	check("chat", true)
	ui.Post(func() {
		app.Sessions.Set([]protocol.SessionSnapshot{{ID: "session-1", WorkspaceID: "ws-1", Status: protocol.SessionStatusIdle}})
	})
	ui.Settle()
	ids = []string{"shortcut:session.interrupt"}
	check("chat at rest", true)
	// Home keeps the workspace that was open.
	ui.Post(func() { app.ActiveNav.Set(state.NavHome) })
	ui.Settle()
	ids = []string{"action:session-split", "shortcut:file.save", "shortcut:session.interrupt"}
	check("Home with a workspace", true)
}

// TestThePaletteDimsWhatHasNoOtherTab has the workspace on screen as the only open one, as the first of two and as the last.
func TestThePaletteDimsWhatHasNoOtherTab(t *testing.T) {
	ui, app, rows := paletteRows(t)
	all := []string{"tab:prev", "tab:next", "tab:close", "tab:close-others", "tab:close-left", "tab:close-right"}
	for _, c := range []struct {
		open, dimmed []string
	}{
		{[]string{"ws-1"}, all},
		{[]string{"ws-1", "ws-2"}, []string{"tab:close-left"}},
		{[]string{"ws-2", "ws-1"}, []string{"tab:close-right"}},
	} {
		ui.Post(func() {
			app.ActiveNav.Set(state.NavWorkspace)
			app.Workspaces.Set([]protocol.Workspace{{ID: "ws-1"}, {ID: "ws-2"}})
			app.SelectedWorkspaceID.Set("ws-1")
			app.OpenWorkspaceTabs.Set(c.open)
		})
		ui.Settle()
		var dimmed []string
		items, _ := rows()
		for _, id := range all {
			if i := slices.IndexFunc(items, func(it base.CommandItem) bool { return it.ID == id }); i < 0 {
				t.Errorf("no row %s", id)
			} else if items[i].Disabled {
				dimmed = append(dimmed, id)
			}
		}
		if !slices.Equal(dimmed, c.dimmed) {
			t.Errorf("with %v open, %v are dimmed, want %v", c.open, dimmed, c.dimmed)
		}
	}
}
