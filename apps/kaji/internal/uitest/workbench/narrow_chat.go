//go:build !js

package workbench

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/desktop"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// insideTheChat fails the test when something in the view with TestID id is cut off by the edges of the conversation.
func insideTheChat(t *testing.T, app *nsgotest.App, id string) {
	t.Helper()
	pane := app.Find("id:primary-pane-host").WindowFrame()
	var walk func(v *nsgotest.View)
	walk = func(v *nsgotest.View) {
		// A block of code scrolls sideways.
		if v.Content.Width > v.Frame.Size.Width+1 {
			return
		}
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

// ChatBesideTools goes on with a conversation while the review is open beside it, in a window of a laptop's size and in the smallest one: the request to allow a command, the waiting messages and the composer stay whole, and the composer keeps the keyboard. Many attached files leave the conversation its room.
func ChatBesideTools(t *testing.T) {
	app, d, st := start(t, 1280, 820)
	openDemo(t, app, d)
	app.Press("id:workbench-review")
	app.WaitFor("id:workbench-tools >> id:tab-diff", 5*time.Second)
	app.WaitFor("id:pane-diff", 5*time.Second)
	app.Settle()
	app.Screenshot("chat-beside-tools/01-review")

	app.Type("id:session-composer", "Please publish the package once the checks of the last change are through")
	app.Key("enter")
	app.WaitFor("id:permission-card", 20*time.Second)
	// While a request waits, what is typed answers it, so other clients queue the messages.
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	session := fixture.ReadState(app, st.SelectedSessionID.GetUntracked)
	for _, text := range []string{"Then write the notes of the release and send them to me for a last look", "Tag it"} {
		if _, err := cl.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: session, Text: text, Queue: true}); err != nil {
			t.Fatal(err)
		}
	}
	fixture.WaitState(t, app, 5*time.Second, func() bool {
		s := st.SelectedSession()
		return s != nil && len(s.QueuedMessages) == 2
	})
	app.Settle()
	app.Screenshot("chat-beside-tools/02-waiting")
	for _, id := range []string{"permission-card", "session-composer", "composer-tray", "session-conversation"} {
		insideTheChat(t, app, id)
	}

	app.Resize(desktop.WindowLimits.MinWidth, 700)
	app.Settle()
	app.Screenshot("chat-beside-tools/03-smallest-window")
	for _, id := range []string{"permission-card", "session-composer", "composer-tray", "session-conversation"} {
		insideTheChat(t, app, id)
	}
	// The chip has no room for a name there, so it shows only the mark of the provider.
	if app.Exists("id:composer-config >> text:/./") {
		t.Errorf("the chip of the smallest window says %q", app.Find("id:composer-config >> text:/./").Text)
	}
	if pane := fixture.ReadState(app, st.ActivePane.GetUntracked); pane != state.PaneChat {
		t.Fatalf("%s took the conversation's place", pane)
	}

	// A tool that opens takes room from the tabs: the one of the conversation stays in sight.
	app.Resize(1280, 820)
	app.Press("id:workbench-tools-close")
	app.WaitForGone("id:workbench-tools", 3*time.Second)
	workspace := fixture.ReadState(app, st.SelectedWorkspace)
	second, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{WorkspaceID: workspace.ID, Cwd: workspace.Cwd, Config: protocol.SessionConfig{Provider: "demo", Title: "Look at the notes of the release"}})
	if err != nil {
		t.Fatal(err)
	}
	tab := "id:session-tab-" + second.ID
	app.WaitFor(tab, 5*time.Second)
	app.Press(tab)
	app.Settle()
	app.Press("id:workbench-review")
	app.WaitFor("id:workbench-tools >> id:tab-diff", 5*time.Second)
	app.Settle()
	app.Screenshot("chat-beside-tools/04-tabs")
	shown, next := app.Find(tab).WindowFrame(), app.Find("id:ws-new-tab").WindowFrame()
	if shown.Origin.X+shown.Size.Width > next.Origin.X {
		t.Errorf("the tab of the conversation at %+v goes on under the button at %+v", shown, next)
	}

	// Many files with long names scroll inside the message box, and in the sent message each keeps to the bubble.
	alone := app.Find("id:session-composer").Frame.Size.Height
	files, names := t.TempDir(), make([]string, 18)
	for i := range names {
		names[i] = fmt.Sprintf("%02d-orders-of-last-night-compared-with-the-list-of-the-warehouse.csv", i+1)
		path := filepath.Join(files, names[i])
		if err := os.WriteFile(path, []byte("order,customer\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		app.Post(func() { st.AttachLocalFile(path) })
	}
	fixture.WaitState(t, app, 20*time.Second, func() bool { return len(st.PendingAttachments.GetUntracked()) == len(names) })
	app.Settle()
	app.Screenshot("chat-beside-tools/05-many-files")
	insideTheChat(t, app, "session-composer")
	if grown := app.Find("id:session-composer").Frame.Size.Height - alone; grown > 110 {
		t.Errorf("the message box grew by %v with %d files", grown, len(names))
	}
	app.Type("id:session-composer", "Which orders are missing?")
	app.Key("enter")
	app.WaitFor("id:user-message >> text:Which orders are missing?", 8*time.Second)
	app.Settle()
	app.Screenshot("chat-beside-tools/06-sent-files")
	insideTheChat(t, app, "session-conversation")
}
