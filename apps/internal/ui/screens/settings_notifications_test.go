//go:build !js

package screens

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestPickedSoundOutlivesTheSystemsCopy picks a sound on a phone, where the system hands the app a copy in a temporary folder and later empties that one.
func TestPickedSoundOutlivesTheSystemsCopy(t *testing.T) {
	r, s := startAway(t, settingsNotifications)
	r.Post(func() {
		s.UpdateNotifications(func(p *protocol.NotificationPreferences) { p.Enabled = true })
		_ = s.NotificationSound.Set(true)
	})
	r.Settle()
	// pick chooses a file with this content and returns the sound in use once it is another one.
	pick := func(content string, temporary bool) (picked, used string) {
		t.Helper()
		picked = filepath.Join(t.TempDir(), "ding.wav")
		if err := os.WriteFile(picked, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		before := s.NotificationPreferences().Sound
		r.PickFiles = func(nsgotest.FilePick) []core.File {
			return []core.File{{Name: "ding.wav", Path: picked, Temporary: temporary}}
		}
		r.Press("id:settings-notify-sound-picker")
		r.Settle()
		r.Press("text:" + locales.NotifySoundFile(s.Scope))
		for end := time.Now().Add(5 * time.Second); s.NotificationPreferences().Sound == before; {
			if time.Now().After(end) {
				t.Fatal("the picked file is not the sound")
			}
			time.Sleep(5 * time.Millisecond)
			r.Settle()
		}
		return picked, s.NotificationPreferences().Sound
	}
	first, kept := pick("one", true)
	if _, err := os.Stat(first); !os.IsNotExist(err) {
		t.Errorf("the system's copy is still there: %v", err)
	}
	_ = os.RemoveAll(filepath.Dir(first))
	if got, err := os.ReadFile(kept); err != nil || string(got) != "one" {
		t.Errorf("the sound is %q, %v", got, err)
	}
	// Another file of the same name is another sound, and only that one is kept.
	_, second := pick("two", true)
	if got, err := os.ReadFile(second); err != nil || string(got) != "two" {
		t.Errorf("the second sound is %q, %v", got, err)
	}
	if left, err := os.ReadDir(filepath.Dir(second)); err != nil || len(left) != 1 {
		t.Errorf("%d sounds are kept, %v", len(left), err)
	}
	// On a computer it is the user's own file, which stays where it is.
	own, used := pick("three", false)
	if _, err := os.Stat(own); err != nil || used != own {
		t.Errorf("the sound is %s, the user's file %v", used, err)
	}
}

// TestSoundFileIsOfferedWhereItCanBeKept opens the choice of a notification sound. A browser gives a page the contents of a chosen file but not where it is, so choosing one did nothing there.
func TestSoundFileIsOfferedWhereItCanBeKept(t *testing.T) {
	for name, tc := range map[string]struct {
		os      core.OS
		offered bool
	}{"browser": {core.OSWeb, false}, "Mac": {core.OSMacOS, true}} {
		t.Run(name, func(t *testing.T) {
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				motion.Flat.Provide(cx, func() bool { return true })
				s := state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
				_ = s.NotificationSound.Set(true)
				return core.Scroll{Children: []core.Node{settingsNotifications(cx, s)}}
			}, nsgotest.Size(1000, 1600), nsgotest.Environment(core.Environment{OS: tc.os, Idiom: core.IdiomDesktop, Locale: "en"}))
			app.Settle()
			app.Press("id:settings-notify-sound-picker")
			app.WaitFor("text:Chime", 3*time.Second)
			if got := app.Exists(`text:"Choose file…"`); got != tc.offered {
				t.Errorf("a file of one's own is offered: %v", got)
			}
		})
	}
}
