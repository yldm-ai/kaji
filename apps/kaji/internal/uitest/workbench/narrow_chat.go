//go:build !js

package workbench

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/desktop"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
)

// insideTheChat fails the test when something in the view with TestID id is cut off by the edges of the conversation.
func insideTheChat(t *testing.T, app *nsgotest.App, id string) {
	t.Helper()
	pane := app.Find("id:primary-pane-host").WindowFrame()
	var walk func(v *nsgotest.View)
	walk = func(v *nsgotest.View) {
		if f := v.WindowFrame(); f.Size.Width > 0 && f.Size.Height > 0 && (f.Origin.X < pane.Origin.X-1 || f.Origin.X+f.Size.Width > pane.Origin.X+pane.Size.Width+1) {
			t.Errorf("%s: %q at %+v is cut off by the conversation at %+v", id, v.Text+v.Props.TestID, f, pane)
			return
		}
		for _, c := range v.Children {
			walk(c)
		}
	}
	walk(app.Find("id:" + id))
}

// ChatBesideTools goes on with a conversation while the review is open beside it, in a window of a laptop's size and in the smallest one: the request to allow a command, the waiting messages and the composer stay whole, and the composer keeps the keyboard.
func ChatBesideTools(t *testing.T) {
	app, d, st := start(t, 1280, 820)
	openDemo(t, app, d)
	app.Press("id:workbench-review")
	app.WaitFor("id:workbench-tools >> id:tab-diff", 5*time.Second)
	app.WaitFor("id:pane-diff", 5*time.Second)
	app.Settle()
	app.Screenshot("chat-beside-tools/01-review")

	send := func(text string) {
		t.Helper()
		app.Type("id:session-composer", text)
		app.Key("enter")
		fixture.WaitState(t, app, 5*time.Second, func() bool { return st.ComposerDraft.GetUntracked() == "" })
	}
	send("Please publish the package once the checks of the last change are through")
	app.WaitFor("id:permission-card", 20*time.Second)
	send("Then write the notes of the release and send them to me for a last look")
	send("Tag it")
	fixture.WaitState(t, app, 5*time.Second, func() bool {
		s := st.SelectedSession()
		return s != nil && len(s.QueuedMessages) == 2
	})
	app.Settle()
	app.Screenshot("chat-beside-tools/02-waiting")
	for _, id := range []string{"permission-card", "session-composer"} {
		insideTheChat(t, app, id)
	}

	app.Resize(desktop.WindowLimits.MinWidth, 700)
	app.Settle()
	app.Screenshot("chat-beside-tools/03-smallest-window")
	for _, id := range []string{"permission-card", "session-composer"} {
		insideTheChat(t, app, id)
	}
	if pane := fixture.ReadState(app, st.ActivePane.GetUntracked); pane != state.PaneChat {
		t.Fatalf("%s took the conversation's place", pane)
	}
}
