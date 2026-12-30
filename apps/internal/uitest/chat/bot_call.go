//go:build !js

package chat

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// homeOf is the home session of a bot, "" before it has one.
func homeOf(t *testing.T, cl *client.Client, botID string) string {
	t.Helper()
	b, err := cl.GetBot(t.Context(), botID)
	if err != nil {
		t.Fatal(err)
	}
	return b.HomeSessionID
}

// BotCall calls a bot that was never written to from its page: the call starts its conversation without a message, and pressing the face silences the bot.
func BotCall(t *testing.T) {
	const first = "What are you working on?"
	fixture.InstallFakeEveryAPI(t, first)
	app, sound, cl, bot := fixture.StartBotCallTestApp(t, false)
	openBot(app, false)

	app.Press("id:bot-call-btn")
	app.WaitFor("id:call-panel >> text:/Listening/", 10*time.Second)
	app.WaitFor("id:call-panel >> text:Luna", 5*time.Second)
	home := homeOf(t, cl, bot.ID)
	if home == "" {
		t.Fatal("the bot has no conversation")
	}
	app.Settle()
	app.Screenshot("voice-call/bot-desktop")
	speakInCall(sound)
	pauseInCall(sound)
	app.WaitUntil(10*time.Second, func() bool { return callHeard(t, cl, home, first) })
	if !callPlays(sound, 20*time.Second) {
		t.Fatal("the bot is silent")
	}
	app.WaitFor("id:call-panel >> text:/Speaking/", 10*time.Second)
	app.Press("id:call-interrupt")
	if callPlays(sound, 300*time.Millisecond) {
		t.Fatal("the bot talks on after it was silenced")
	}
	app.Press("id:bot-call-btn")
	app.WaitForGone("id:call-panel", 10*time.Second)
	if sound.Open() {
		t.Fatal("the microphone stays open after hanging up")
	}
}

// PhoneBotCall is a call with a bot on the phone: it covers the app, shrinks to a bar and comes back, talking over the bot silences it, a request is answered in the call, and hanging up ends it.
func PhoneBotCall(t *testing.T) {
	const first, second, third = "What are you working on?", "Wait, not that one.", "Publish the package."
	fixture.InstallFakeEveryAPI(t, first, second, third)
	app, sound, cl, bot := fixture.StartBotCallTestApp(t, true)
	openBot(app, true)
	app.Settle()
	app.Screenshot("voice-call/phone-bot")

	// 1. The call covers the app.
	app.Press("id:bot-call-btn")
	app.WaitFor("id:call-page >> text:/Listening/", 10*time.Second)
	app.WaitFor("id:call-page >> text:Luna", 5*time.Second)
	home := homeOf(t, cl, bot.ID)
	app.Settle()
	app.Screenshot("voice-call/phone-listening")

	// 2. The words show and reach the bot, whose reply is spoken.
	speakInCall(sound)
	app.WaitFor("id:call-page >> text:"+first, 10*time.Second)
	app.Screenshot("voice-call/phone-hearing")
	pauseInCall(sound)
	app.WaitUntil(10*time.Second, func() bool { return callHeard(t, cl, home, first) })
	if !callPlays(sound, 20*time.Second) {
		t.Fatal("the bot is silent")
	}
	app.WaitFor("id:call-page >> text:/Speaking/", 10*time.Second)
	app.Screenshot("voice-call/phone-speaking")

	// 3. Talking over the bot silences it.
	speakInCall(sound)
	app.WaitFor("id:call-page >> text:"+second, 10*time.Second)
	if callPlays(sound, 300*time.Millisecond) {
		t.Fatal("the bot talks on while the user speaks")
	}
	pauseInCall(sound)
	app.WaitUntil(10*time.Second, func() bool { return callHeard(t, cl, home, second) })

	// 4. Small, the call goes on over the bot's page.
	app.Press("id:call-shrink")
	app.WaitForGone("id:call-page", 5*time.Second)
	app.WaitFor("id:call-bar", 5*time.Second)
	if !sound.Open() {
		t.Fatal("making the call small ended it")
	}
	app.Settle()
	app.Screenshot("voice-call/phone-bar")
	app.Press("id:call-bar-mic")
	app.Settle()
	if !sound.Muted() {
		t.Fatal("the call bar did not mute the microphone")
	}
	app.Screenshot("voice-call/phone-bar-muted")
	if bar, tab := app.Find("id:call-bar").WindowFrame(), app.Find("id:bot-tab-memory").WindowFrame(); bar.Origin.Y+bar.Size.Height > tab.Origin.Y {
		t.Fatalf("call bar %+v covers the bot tabs at %+v", bar, tab)
	}
	app.Press("id:bot-tab-memory")
	app.WaitFor("id:bot-memory-tab", 5*time.Second)
	app.Press("id:bot-tab-messages")
	app.WaitFor("id:bot-chat-input", 5*time.Second)
	app.Press("id:call-return")
	app.WaitFor("id:call-page", 5*time.Second)
	if !sound.Muted() {
		t.Fatal("returning to the call unmuted the microphone")
	}
	app.Press("id:call-mic")
	app.Settle()
	if sound.Muted() {
		t.Fatal("the full call did not unmute the microphone")
	}

	// 5. What the bot asks is answered in the call. The demo agent asks before it publishes.
	app.WaitUntil(20*time.Second, func() bool { return fixture.SessionAttention(t, cl, home).Status == protocol.SessionStatusIdle })
	speakInCall(sound)
	pauseInCall(sound)
	app.WaitUntil(10*time.Second, func() bool { return callHeard(t, cl, home, third) })
	app.WaitFor("id:call-request", 15*time.Second)
	app.Settle()
	app.Screenshot("voice-call/phone-request")
	// A card that just came up ignores taps meant for what was there before.
	app.Advance(time.Second)
	app.Press("id:call-perm-allow")
	app.WaitUntil(15*time.Second, func() bool { return len(fixture.SessionAttention(t, cl, home).PendingPermissions) == 0 })
	app.WaitUntil(10*time.Second, func() bool { app.Advance(200 * time.Millisecond); return !app.Exists("id:call-request") })

	// 6. Hanging up ends it.
	app.Press("id:call-hang-up")
	app.WaitForGone("id:call-page", 10*time.Second)
	if sound.Open() || app.Exists("id:call-bar") {
		t.Fatal("the call goes on after hanging up")
	}
}

func openBot(app *nsgotest.App, phone bool) {
	if phone {
		app.WaitFor("id:tab-bar", 10*time.Second)
		fixture.PressMobileTab(app, "tab-team")
	} else {
		app.WaitFor("id:sidebar-bot-luna", 10*time.Second)
		app.Press("id:sidebar-bot-luna")
	}
	if phone {
		app.WaitFor("id:bots-hub-row-luna", 10*time.Second)
		app.Press("id:bots-hub-row-luna")
	}
	app.WaitFor("id:bot-workspace", 5*time.Second)
	app.WaitFor("id:bot-call-btn", 5*time.Second)
}
