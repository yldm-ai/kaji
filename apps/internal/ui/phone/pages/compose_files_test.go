//go:build !js

package pages

import (
	"io"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone/navigation"
	orderui "github.com/yldm-ai/kaji/apps/internal/ui/phone/orders"
)

// TestComposeTakesFilesWithoutAPath picks a file for new work in a browser, which names no path.
func TestComposeTakesFilesWithoutAPath(t *testing.T) {
	r := startCompose(t, navigation.ComposeTarget{Provider: "codex"})
	r.PickFiles = func(nsgotest.FilePick) []core.File {
		return []core.File{{Name: "notes.txt", MIME: "text/plain", Size: 5, Opener: func() (io.ReadCloser, error) { return io.NopCloser(strings.NewReader("notes")), nil }}}
	}
	r.Press("id:compose-attach")
	r.Settle()
	if len(r.FilePicks) != 1 {
		t.Fatalf("%d picks", len(r.FilePicks))
	}
	if ups, atts := r.s.Home.Uploads(), r.s.Home.Attachments(); len(ups)+len(atts) != 1 {
		t.Fatalf("on the way %+v, there %+v", ups, atts)
	}
}

// startDictating is startCompose on a phone that recognizes speech.
func startDictating(t *testing.T) *phoneHostRig {
	t.Helper()
	sessions, ready := phoneCompany()
	r := startPhoneHost(t, sessions, ready, composePage, nsgotest.Environment(core.Environment{Locale: "en", Speech: true}))
	navigation.Of(r.s.Shell).OpenCompose(navigation.ComposeTarget{Provider: "codex"})
	r.Settle()
	r.Advance(time.Second)
	return r
}

// TestComposeListensUntilTheMicrophoneIsPressedAgain dictates with the button, which is built anew as the page starts to listen.
func TestComposeListensUntilTheMicrophoneIsPressedAgain(t *testing.T) {
	r := startDictating(t)
	r.Press("id:compose-mic")
	r.Settle()
	if r.Speech == nil {
		t.Fatal("the page stopped listening at once")
	}
	r.HearSpeech("Rebuild this page", true)
	r.Settle()
	if got := r.Find("id:home-dispatch-input").Text; got != "Rebuild this page" {
		t.Errorf("the page has %q", got)
	}
	r.Press("id:compose-mic")
	r.Settle()
	if r.Speech != nil {
		t.Error("the page listens on after the second press")
	}
}

// TestComposeLeavesTheMicrophoneToACall opens the page to dictate, and presses the microphone, while a call goes on in its bar.
func TestComposeLeavesTheMicrophoneToACall(t *testing.T) {
	r := startDictating(t)
	r.Post(func() { r.s.Call.SessionID.Set("session-ken") })
	r.Settle()
	r.Post(func() { navigation.Of(r.s.Shell).ComposeDictate.Set(true) })
	r.Settle()
	if r.Speech != nil {
		t.Fatal("the page opened to dictate listens while the call has the microphone")
	}
	r.Press("id:compose-mic")
	r.Settle()
	if r.Speech != nil {
		t.Error("the button listens while the call has the microphone")
	}
}

// TestComposeKeepsWhatIsTypedWhileItListens corrects the words that the page has heard and says more.
func TestComposeKeepsWhatIsTypedWhileItListens(t *testing.T) {
	r := startDictating(t)
	const field = "id:home-dispatch-input"
	r.Press("id:compose-mic")
	r.Settle()
	r.HearSpeech("Rebuild this cage", false)
	r.Settle()
	r.Clear(field)
	r.Type(field, "Rebuild this page")
	r.Settle()
	r.HearSpeech("Rebuild this cage and test it", true)
	r.Settle()
	if got := r.Find(field).Text; got != "Rebuild this page and test it" {
		t.Errorf("the page has %q", got)
	}
}

// composePage is the page of a new conversation in either of its places.
func composePage(cx *core.Scope, app *state.AppState, s *orderui.PhoneStudio) core.Node {
	over, beside := PhoneCompose(cx, app, s)
	return core.Group{over, beside}
}
