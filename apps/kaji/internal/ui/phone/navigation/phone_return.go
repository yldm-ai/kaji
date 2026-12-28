package navigation

import (
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
)

const (
	leftConversationKey = "kaji.leftConversation"
	// returnWithin is how long after it was left a start still leads back to the conversation. Later, what waits for the user is the better page to begin with.
	returnWithin = time.Hour
	// returnWait is how long a start waits for the computer to know the session. A page that changes later than that takes the user by surprise.
	returnWait = 5 * time.Second
)

// leftConversation is the conversation a phone showed as the app went to the background, or had under a page as the changes or a file, zero while it is in front or showed something else.
type leftConversation struct {
	Server  string `json:"server,omitempty"`
	Session string `json:"session,omitempty"`
	At      int64  `json:"at,omitempty"`
}

// WatchReturn leads the compact layout of a phone or tablet back to the conversation it showed when the system ended the app in the background, as phones do for want of memory. An app that ended in front starts on its first page, so that a page which breaks it is not opened again. Whatever else brought the app up, and whatever the user does first, wins.
func (sh *Stack) WatchReturn(cx *core.Scope) {
	s := sh.app
	// A safe start leaves the kept conversation for the next one.
	if idiom := cx.Env().Idiom(); idiom != core.IdiomPhone && idiom != core.IdiomTablet || s.SafeStart() {
		return
	}
	place := core.NewPersisted(cx, leftConversationKey, leftConversation{}, core.PersistOptions{})
	left := place.GetUntracked()
	cx.Effect(func() {
		away := cx.Env().Lifecycle() == core.LifecycleBackground
		cx.Untrack(func() {
			switch {
			case !away:
				if place.Get() != (leftConversation{}) {
					_ = place.Set(leftConversation{})
				}
			case s.SinglePane.Get() && slices.ContainsFunc(sh.PhoneRoutes(), func(r PhoneRoute) bool { return r.Page == PhoneThread }) && s.SelectedSessionID.Get() != "":
				_ = place.Set(leftConversation{Server: s.ServerInfo.Get().ServerID, Session: s.SelectedSessionID.Get(), At: cx.WallTime().Unix()})
			}
		})
	})
	if age := cx.WallTime().Sub(time.Unix(left.At, 0)); left.Session == "" || age < 0 || age > returnWithin || s.HasLaunchSession() {
		return
	}
	target, tab := state.SessionDeepLink{ServerID: left.Server, SessionID: left.Session}, sh.phoneTab.GetUntracked()
	waiting := true
	cx.AfterFunc(returnWait, func() { waiting = false })
	cx.Effect(func() {
		if !waiting || !s.SinglePane.Get() {
			return
		}
		if sh.PhoneTop().Page != "" || sh.phoneTab.Get() != tab || s.HasPendingDestination() {
			waiting = false
			return
		}
		if s.ServerInfo.Get().ServerID != target.ServerID {
			return
		}
		a := s.Session(target.SessionID)
		if a == nil || a.Archived {
			return
		}
		for _, w := range s.Workspaces.Get() {
			if w.ID == a.WorkspaceID && !w.Archived {
				waiting = false
				cx.Untrack(func() { s.OpenSessionDeepLink(target) })
				return
			}
		}
	})
}
