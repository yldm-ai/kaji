//go:build !js

package acceptance

import (
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fixture"
)

// WindowPartsByKey walks the parts of the window with F6 and back with Shift+F6: the sidebar, the conversation, the review beside it, the files and the terminals, past the ones that do not show, and back to where the keyboard was in each. In a terminal both keys go to its program, and another one leads out.
func WindowPartsByKey(t *testing.T) {
	app, d, get := startShellNavApp(t, 1500, 900)
	st := get()
	app.WaitFor("id:welcome-start-demo", 5*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface >> text:Analysis for", fixture.DemoStart)
	app.Settle()
	parts := &st.Shell.Parts
	at := func(want *state.WindowPart, key string) {
		t.Helper()
		app.Key(key)
		app.Settle()
		ok := fixture.ReadState(app, func() bool {
			if want == &parts.Page && (parts.Beside.View.HoldsFocus() || parts.Files.View.HoldsFocus() || parts.Terminals.View.HoldsFocus()) {
				return false
			}
			return want.View.HoldsFocus()
		})
		if !ok {
			t.Fatalf("%s did not reach the part", key)
		}
	}
	app.Post(func() {
		st.ExplorerOpen.Set(false)
		st.ActivePane.Set(state.PaneChat)
	})
	app.Focus("id:session-composer-input")
	// Only the sidebar and the conversation show.
	at(&parts.Sidebar, "f6")
	if !fixture.ReadState(app, parts.SidebarList.HoldsFocus) {
		t.Error("the sidebar did not start in its list")
	}
	at(&parts.Page, "f6")
	app.Type("id:session-composer-input", "typed after F6")

	app.Post(func() {
		st.ExplorerOpen.Set(true)
		st.ToggleReviewSplit()
		if !st.DockVisible() {
			st.Shell.ToggleTerminalDock()
		}
	})
	app.WaitFor("id:desktop-explorer-panel", 3*time.Second)
	app.WaitFor("id:split-pane-host", 3*time.Second)
	app.WaitFor("id:terminal-dock >> id:terminal-active", 10*time.Second)
	app.Focus("id:session-composer-input")
	at(&parts.Beside, "f6")
	at(&parts.Files, "f6")
	at(&parts.Terminals, "f6")
	fixture.WaitState(t, app, 5*time.Second, func() bool { return st.FocusedTerminalID.GetUntracked() == st.ActiveTerminalID.GetUntracked() })
	cl, terminal := fixture.DialTestDaemon(t, d), fixture.ReadState(app, st.ActiveTerminalID.GetUntracked)
	shows := func(text string) func() bool {
		return func() bool {
			out, err := cl.CaptureTerminal(t.Context(), terminal)
			return err == nil && strings.Contains(out, text)
		}
	}
	// cat shows the keys that a program gets, F6 as ESC [17~ and Shift+F6 as ESC [17;2~.
	if err := cl.SendTerminalInput(t.Context(), terminal, "clear; echo re''ady; cat -v\r"); err != nil {
		t.Fatal(err)
	}
	app.WaitUntil(10*time.Second, shows("ready"))
	at(&parts.Terminals, "f6")
	at(&parts.Terminals, "shift+f6")
	app.WaitUntil(5*time.Second, shows("^[[17~^[[17;2~"))
	at(&parts.Files, "mod+shift+f6")
	at(&parts.Beside, "shift+f6")
	at(&parts.Page, "shift+f6")
	at(&parts.Sidebar, "shift+f6")
	at(&parts.Terminals, "shift+f6")
	at(&parts.Files, "mod+shift+f6")
	at(&parts.Beside, "shift+f6")
	at(&parts.Page, "shift+f6")
	at(&parts.Sidebar, "shift+f6")

	// Nothing moves under a dialog.
	app.Key("mod+k")
	app.WaitFor("id:command-center-palette", 3*time.Second)
	app.Key("f6")
	app.Settle()
	if fixture.ReadState(app, func() bool { return parts.Sidebar.View.HoldsFocus() || parts.Page.View.HoldsFocus() }) {
		t.Error("F6 took the keyboard out of the command center")
	}
}
