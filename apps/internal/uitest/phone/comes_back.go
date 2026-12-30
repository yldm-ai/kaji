//go:build !js

package phone

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// MobileComesBack ends the app in the background, as a phone does for want of memory: it starts on the conversation it showed. One that ended in front, or was left long ago, starts on its first page.
func MobileComesBack(t *testing.T) {
	const kept = "kaji.leftConversation"
	d := fixture.StartTestDaemon(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	res, err := fixture.DialTestDaemon(t, d).CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), Title: "Login", InitialSession: &protocol.SessionConfig{Provider: "demo"}, InitialPrompt: "Explain the login flow"})
	if err != nil || res.Session == nil {
		t.Fatalf("create workspace: %v", err)
	}
	env := core.Environment{Locale: "en"}
	// Each start is a moment after the app before it ended, whose clock ran ahead while the test waited.
	now := time.Now()
	start := func(entry string) *nsgotest.App {
		entries := map[string]string{}
		if entry != "" {
			entries[kept] = entry
		}
		return startPhoneOn(t, d, nsgotest.Environment(env), nsgotest.WallTime(now), nsgotest.Idiom(core.IdiomPhone), fixture.EnglishStorage(entries))
	}

	app := start("")
	app.WaitFor("id:tab-bar", 10*time.Second)
	fixture.PressMobileTab(app, "tab-spaces")
	app.WaitFor("id:ws-row-"+res.Workspace.ID, 10*time.Second)
	app.Press("id:ws-row-" + res.Workspace.ID)
	app.WaitFor("id:session-conversation", 10*time.Second)
	// A page over the conversation does not hide which one it was.
	app.Press("id:thread-contact")
	app.WaitFor("id:phone-contact", 3*time.Second)
	left := env
	left.Lifecycle = core.LifecycleBackground
	app.SetEnvironment(left)
	entry, ok := app.Storage().GetItem(kept)
	if !ok {
		t.Fatal("nothing says which conversation was left")
	}
	// Back in front, the app keeps none for the next start.
	app.SetEnvironment(env)
	if front, _ := app.Storage().GetItem(kept); front == entry {
		t.Fatal("an app in front still has a conversation to come back to")
	}

	now = app.Clock.WallTime()
	again := start(entry)
	again.WaitFor("id:session-conversation >> id:user-message >> text:Explain the login flow", 10*time.Second)

	// A loop can be set up without knowing its command, and leaving that writes nothing into the message.
	again.Type("id:session-composer-input", "And the cookie?")
	again.Press("id:thread-contact")
	again.WaitFor("id:contact-more", 3*time.Second)
	again.Press("id:contact-more")
	again.WaitFor("id:contact-loop", 3*time.Second)
	if again.Exists("id:contact-move") {
		t.Fatal("a session can be moved where there is no other computer")
	}
	again.Press("id:contact-loop")
	again.WaitFor("id:loop-dialog", 3*time.Second)
	again.Key("escape")
	again.WaitForGone("id:loop-dialog", 3*time.Second)
	if got := again.Find("id:session-composer-input").Text; got != "And the cookie?" {
		t.Fatalf("the message is %q after the loop was left", got)
	}

	// A side chat takes what is written as its question.
	again.Press("id:thread-contact")
	again.WaitFor("id:contact-more", 3*time.Second)
	again.Press("id:contact-more")
	again.WaitFor("id:contact-side-chat", 3*time.Second)
	again.Press("id:contact-side-chat")
	again.WaitFor("id:compact-side-chat-sheet >> id:side-chat-conversation >> text:And the cookie?", 10*time.Second)
	again.Key("escape")
	again.WaitForGone("id:compact-side-chat-sheet", 3*time.Second)
	again.Press("id:btn-mobile-back")
	again.WaitForGone("id:session-conversation", 5*time.Second)
	again.WaitFor("id:tab-bar", 5*time.Second)

	now = again.Clock.WallTime()
	long := `{"version":0,"value":{"server":` + strconv.Quote(d.ServerID()) + `,"session":` + strconv.Quote(res.Session.ID) + `,"at":` + strconv.FormatInt(now.Add(-2*time.Hour).Unix(), 10) + `}}`
	later := start(long)
	later.WaitFor("id:tab-bar", 10*time.Second)
	fixture.PressMobileTab(later, "tab-control")
	// Control lists the session, so the app knows it. Its turn is over, so it is not among those at work.
	later.WaitFor("id:control-chips-all", 3*time.Second)
	later.Press("id:control-chips-all")
	later.WaitUntil(10*time.Second, func() bool { return later.Exists("text:Login") })
	later.Settle()
	if later.Exists("id:session-conversation") {
		t.Fatal("a conversation left two hours ago opened by itself")
	}
}
