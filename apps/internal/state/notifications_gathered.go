package state

import (
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/locales"
)

// gatheredNotificationID names the notification that stands for several finishes.
const gatheredNotificationID = "gathered:finished"

// FinishedNoticeEvery are the choices of how often finishes notify, in minutes: at once, or gathered.
var FinishedNoticeEvery = []int{0, 15, 60}

// gatheredNotices holds what finished back until the user wants to hear of it: with the first finish the system gets a notification for later, which each further one replaces with one about all. The system shows it at its time, whether the app still runs or not.
type gatheredNotices struct {
	items []core.Notification
	due   time.Time
	shown string // the ID the pending notification has
	turn  int    // counts the changes, so that a notification on its way to the system is dropped once a later change replaced it
}

func (g *gatheredNotices) clear() { *g = gatheredNotices{turn: g.turn + 1} }

// GathersFinished reports whether this device can hold finishes back (tracked).
func (s *AppState) GathersFinished() bool { return s.Scope.Env().CanScheduleNotifications() }

// notifyFinished shows n, which is about something that finished, now or with the others of its interval.
func (s *AppState) notifyFinished(n core.Notification) {
	every := s.NotifyFinishedEvery.GetUntracked()
	if every <= 0 || !core.Untracked(s.Scope, s.GathersFinished) {
		s.showNotification(n, nil)
		return
	}
	g, now := &s.gathered, s.Scope.WallTime()
	if len(g.items) > 0 && !now.Before(g.due) {
		// What was gathered has been shown.
		g.clear()
	}
	if len(g.items) == 0 {
		g.due = now.Add(time.Duration(every) * time.Minute)
	}
	g.items = append(slices.DeleteFunc(g.items, func(o core.Notification) bool { return o.ID == n.ID }), n)
	s.scheduleGathered()
}

// notifyNow shows n, which cannot wait. It says the newest about its session or terminal, so an earlier finish of that is not told anymore.
func (s *AppState) notifyNow(n core.Notification) {
	s.dropGathered(n.ID)
	s.showNotification(n, nil)
}

// retireNotification takes the notification id away, also out of those still gathered.
func (s *AppState) retireNotification(id string) {
	s.Scope.CloseNotification(id)
	s.dropGathered(id)
}

func (s *AppState) dropGathered(id string) {
	g := &s.gathered
	at := slices.IndexFunc(g.items, func(n core.Notification) bool { return n.ID == id })
	if at < 0 {
		return
	}
	g.items = slices.Delete(g.items, at, at+1)
	switch {
	case len(g.items) == 0:
		s.Scope.CloseNotification(g.shown)
		g.clear()
	case s.Scope.WallTime().Before(g.due):
		s.scheduleGathered()
	}
}

// scheduleGathered hands the system what is gathered now. A single finish keeps its own notification, with what a press on it opens.
func (s *AppState) scheduleGathered() {
	g := &s.gathered
	n := g.items[0]
	if len(g.items) > 1 {
		names := make([]string, 0, len(g.items))
		for _, o := range g.items {
			names = append(names, o.Title)
		}
		n = core.Notification{ID: gatheredNotificationID, Title: locales.NotifyGathered(s.Scope, len(g.items)), Body: strings.Join(names, "\n")}
	}
	if g.shown != "" && g.shown != n.ID {
		s.Scope.CloseNotification(g.shown)
	}
	g.shown, n.At = n.ID, g.due
	g.turn++
	turn := g.turn
	s.showNotificationWhile(n, func() bool { return s.gathered.turn == turn }, nil)
}
