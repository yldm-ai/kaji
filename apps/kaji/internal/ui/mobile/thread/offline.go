package thread

import (
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// keptAt is when the phone kept what the page shows of a computer that has not sent it since the app started: the conversation, or the list its title comes from (tracked).
func (t *phoneThread) keptAt() time.Time {
	if at := t.App.PhoneCopy.ChatAt(t.SessionID()); !at.IsZero() {
		return at
	}
	return t.App.PhoneCopy.ListAt()
}

// copyGrace is how long a computer that answers may take to send a conversation before the page says that it shows a copy.
const copyGrace = 5 * time.Second

// lateCopy is keptAt for the bar, zero while a computer that answers has had less than copyGrace to send its own. Every conversation the phone kept opens with its copy.
func (t *phoneThread) lateCopy(cx *core.Scope) func() time.Time {
	late := core.NewSignal(cx, false)
	cx.Effect(func() {
		waiting := phone.Online(t.App) && !t.keptAt().IsZero()
		late.Set(false)
		if waiting {
			cx.AfterFunc(copyGrace, func() { late.Set(true) })
		}
	})
	return func() time.Time {
		if phone.Online(t.App) && !late.Get() {
			return time.Time{}
		}
		return t.keptAt()
	}
}

// notKept says that the phone holds nothing of a conversation whose computer does not answer, where bare says that none of it shows.
func (t *phoneThread) notKept(cx *core.Scope, bare func() bool) core.Node {
	away := func() bool {
		status := t.App.ShownStatus()
		return status != "" && status != "connected" && status != "connecting"
	}
	return core.Show{When: func() bool { return bare() && t.Unread() && away() }, Then: func(cx *core.Scope) core.Node {
		return core.View{TestID: "thread-not-kept", Children: []core.Node{phone.EmptyList(cx, lucide.WifiOff, func() string { return locales.ThreadNotKept(cx) })}}
	}}
}
