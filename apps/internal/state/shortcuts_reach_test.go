//go:build !js && !ios && !android

package state

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
)

func TestPreferredEditor(t *testing.T) {
	cx := core.NewRoot(core.RootOptions{Storage: core.NewStore(mapBackend{}), Post: func(func()) {}})
	app := &AppState{
		Scope:        cx,
		Hosts:        core.NewSignalFunc(cx, []HostEntry{{ID: "local", IsLocal: true}, {ID: "ssh", Transport: HostTransportSSH}, {ID: "relay"}}, nil),
		ActiveHostID: core.NewSignal(cx, "local"),
		Shell:        &ShellUIState{LastEditor: core.NewPersisted(cx, "kaji.lastEditor", "", core.PersistOptions{})},
	}
	app.Shell.OwnEditor = core.NewSignal(cx, ExternalEditor{})
	want := func(when, id string) {
		t.Helper()
		if ed, ok := app.PreferredEditor(); ed.ID != id || ok != (id != "") {
			t.Errorf("%s: %q, %v; want %q", when, ed.ID, ok, id)
		}
	}
	want("none installed", "")
	app.ExternalEditors = []ExternalEditor{{ID: "xcode"}, {ID: "vscode"}, {ID: "zed"}, {ID: "finder"}}
	want("never chosen", "xcode")
	_ = app.Shell.LastEditor.Set("zed")
	want("the last one", "zed")
	app.Shell.OwnEditor.Set(ExternalEditor{ID: "own"})
	if list := app.Editors(); len(list) != 5 || list[3].ID != "own" || list[4].ID != "finder" {
		t.Errorf("editors = %+v", list)
	}
	_ = app.Shell.LastEditor.Set("own")
	want("the user's own", "own")
	_ = app.Shell.LastEditor.Set("finder")
	app.ActiveHostID.Set("ssh")
	want("one that opens folders over SSH", "vscode")
	app.ActiveHostID.Set("relay")
	want("out of reach", "")
}

func TestReachShortcutsWaitForAWorkspace(t *testing.T) {
	cx := core.NewRoot(core.RootOptions{Storage: core.NewStore(mapBackend{}), Post: func(func()) {}})
	app := &AppState{Scope: cx, ActiveNav: core.NewSignal(cx, NavHome), SelectedWorkspaceID: core.NewSignal(cx, "ws-1"), SelectedSessionID: core.NewSignal(cx, "")}
	live := func(id string) bool {
		a, ok := ShortcutActionByID(id)
		if !ok {
			t.Fatalf("no action %s", id)
		}
		return a.Live(app)
	}
	if live(ActionFocusComposer) || live(ActionDictate) {
		t.Error("the composer's keys are bound where none shows")
	}
	app.ActiveNav.Set(NavWorkspace)
	if !live(ActionFocusComposer) || !live(ActionDictate) || live(ActionSideChat) || live(ActionNewTitle) {
		t.Error("in a workspace without a session")
	}
	app.SelectedSessionID.Set("s-1")
	if !live(ActionSideChat) || !live(ActionNewTitle) {
		t.Error("the session's keys are not bound")
	}
}

func TestDefaultKeysAreFree(t *testing.T) {
	for i, a := range ShortcutActions {
		for _, b := range ShortcutActions[i+1:] {
			if a.Default != "" && a.Default == b.Default && a.SharesKeysWith(b) && a.Live == nil && b.Live == nil {
				t.Errorf("%s and %s both have %s", a.ID, b.ID, a.Default)
			}
		}
	}
	for _, a := range reachShortcuts {
		for _, b := range ShortcutActions {
			if a.Default != "" && a.ID != b.ID && a.Default == b.Default && a.SharesKeysWith(b) {
				t.Errorf("%s and %s both have %s", a.ID, b.ID, a.Default)
			}
		}
		for _, key := range terminalSplitKeys {
			if a.Default == key {
				t.Errorf("%s has a terminal's key %s", a.ID, key)
			}
		}
	}
}
