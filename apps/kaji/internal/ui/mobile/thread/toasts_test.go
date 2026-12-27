//go:build !js

package thread

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
)

// TestToastsStandAboveTheComposer shows a toast in a conversation: it leaves the text field free, also when the field opens under it.
func TestToastsStandAboveTheComposer(t *testing.T) {
	s, _ := startLive(t, loginTurn(), func(cx *core.Scope, app *state.AppState) core.Node {
		return core.View{Style: core.Style{FlexGrow: 1}, Children: []core.Node{PhoneView(cx, app), phone.Toasts(app)}}
	})
	above := func() bool {
		toast, composer := s.Find("text:Message withdrawn").WindowFrame(), s.Find("id:session-composer").WindowFrame()
		return toast.Origin.Y+toast.Size.Height <= composer.Origin.Y
	}
	s.state.Toasts.Show(ui.ToastContent{Title: "Message withdrawn", Description: "Check the tax too", Duration: -1})
	s.WaitFor("text:Message withdrawn", 3*time.Second)
	s.WaitUntil(3*time.Second, above)
	s.Type("id:session-composer-input", "Commit\nand\npush")
	s.WaitUntil(3*time.Second, above)
}
