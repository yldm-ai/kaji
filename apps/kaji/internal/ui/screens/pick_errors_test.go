//go:build !js

package screens

import (
	"errors"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestChoosingAFileSaysWhyItFailed has the file picker fail for the sound of the notifications and for the files of a card.
func TestChoosingAFileSaysWhyItFailed(t *testing.T) {
	const why = "the file picker could not open"
	failing := func(t *testing.T, r *nsgotest.App, choose func()) {
		t.Helper()
		r.SetPickError(errors.New(why))
		choose()
		r.Settle()
		if len(r.FilePicks) != 1 || !r.Exists("text:"+why) {
			t.Errorf("%d file picks, and the failure is said: %v", len(r.FilePicks), r.Exists("text:"+why))
		}
	}
	t.Run("sound", func(t *testing.T) {
		r, s := startAway(t, settingsNotifications)
		r.Post(func() {
			s.UpdateNotifications(func(p *protocol.NotificationPreferences) { p.Enabled = true })
			_ = s.NotificationSound.Set(true)
		})
		r.Settle()
		failing(t, r, func() {
			r.Press("id:settings-notify-sound-picker")
			r.Settle()
			r.Press("text:" + locales.NotifySoundFile(s.Scope))
		})
	})
	t.Run("card", func(t *testing.T) {
		r, _ := startAway(t, func(cx *core.Scope, s *state.AppState) core.Node {
			return BoardCardForm(cx, s, protocol.BoardCard{}, func(protocol.BoardCard, func(bool)) {}, func() {})
		})
		failing(t, r, func() { r.Press("id:board-card-attach") })
	})
}
