package state

import (
	"fmt"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// connLogLimit is how many events the connection log keeps, the newest.
const connLogLimit = 500

// connEvent is one thing that happened to the connection, repeated until last.
type connEvent struct {
	at, last time.Time
	times    int
	text     string
}

// ConnLog is what this app's own connection went through since the app started: every state, every reason of a failure, and what the device did meanwhile, which only the device can tell. It names no computer; a reason says what the system said, so an address may be in it.
type ConnLog struct {
	events []connEvent
	rev    *core.Signal[int]
}

func newConnLog(cx *core.Scope) *ConnLog { return &ConnLog{rev: core.NewSignal(cx, 0)} }

// add notes text at now. The app dials again and again, so one line stands for the same event repeated.
func (l *ConnLog) add(now time.Time, text string) {
	if n := len(l.events); n > 0 && l.events[n-1].text == text {
		l.events[n-1].times++
		l.events[n-1].last = now
	} else {
		l.events = append(l.events, connEvent{at: now, last: now, times: 1, text: text})
		if over := len(l.events) - connLogLimit; over > 0 {
			l.events = append(l.events[:0], l.events[over:]...)
		}
	}
	l.rev.Update(func(n int) int { return n + 1 })
}

// Text is the log of the last span before now, all of it for 0, a line for each event (tracked).
func (l *ConnLog) Text(now time.Time, span time.Duration) string {
	l.rev.Get()
	const layout = "2006-01-02 15:04:05"
	var b strings.Builder
	for _, e := range l.events {
		if span > 0 && now.Sub(e.last) > span {
			continue
		}
		b.WriteString(e.at.Format(layout) + "  " + e.text)
		if e.times > 1 {
			fmt.Fprintf(&b, " (%d times, last %s)", e.times, e.last.Format(layout))
		}
		b.WriteByte('\n')
	}
	return b.String()
}

// logConnection keeps ConnLog.
func (s *AppState) logConnection(cx *core.Scope) {
	note := func(text string) { cx.Untrack(func() { s.ConnLog.add(cx.WallTime(), text) }) }
	cx.Effect(func() {
		status := s.ConnStatus.Get()
		if reason := core.Untracked(cx, s.ConnError.Get); status == "disconnected" && reason != "" {
			status += ": " + reason
		}
		// connFailed says why there is an error.
		if status != "error" {
			note(status)
		}
	})
	cx.Effect(func() {
		switch cx.Env().Lifecycle() {
		case core.LifecycleActive:
			note("app in front")
		case core.LifecycleBackground:
			note("app in the background")
		}
	})
	cx.Effect(func() {
		if cx.Env().Network().Online {
			note("network online")
		} else {
			note("network offline")
		}
	})
}

// ShareConnLog hands the log of the last span to another app of this device as a file, without the access keys that a reason of a failure may quote.
func (s *AppState) ShareConnLog(span time.Duration) {
	cx := s.Scope
	now := cx.WallTime()
	head := fmt.Sprintf("Kaji %s, server %s\nWritten %s\n\n", core.App().Version, s.ServerInfo.GetUntracked().Version, now.Format(time.RFC3339))
	text := core.Untracked(cx, func() string { return s.ConnLog.Text(now, span) })
	s.share(core.ShareOptions{Files: []core.SharedFile{{Name: "kaji-connection-" + now.Format("20060102-150405") + ".log", Data: []byte(protocol.MaskKeys(head + text))}}})
}
