package state

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo/widget"
	"github.com/yldm-ai/kaji/apps/internal/locales"
)

const (
	// waitingIntent is nsgo.yaml's intent that asks what waits for the user.
	waitingIntent = "waiting"
	// spokenWait bounds the answer of the computers, as the system gives up on an intent after about half a minute and a spoken question lets nobody wait that long.
	spokenWait = 12 * time.Second
	// spokenNames is how many conversations an answer names.
	spokenNames = 3
)

// AnswerIntent tells Siri and the Shortcuts app what waits for the user on every computer; main gives it to widget.OnIntent. It only reads: a request is answered in the app.
func AnswerIntent(ctx context.Context, in widget.Intent) (string, error) {
	if in.ID != waitingIntent {
		return "", fmt.Errorf("unknown intent %s", in.ID)
	}
	// Without a window the app has neither the addresses of the computers nor their credentials.
	closed := func() (string, error) { return locales.In(in.Language).SpokenNotOpen(), nil }
	for deadline := time.Now().Add(liveWindowWait); ; time.Sleep(50 * time.Millisecond) {
		liveWindow.Lock()
		l := liveWindow.live
		liveWindow.Unlock()
		if l != nil {
			if text, ok := l.whatWaits(ctx); ok {
				return text, nil
			}
			return closed()
		}
		if ctx.Err() != nil || time.Now().After(deadline) {
			return closed()
		}
	}
}

// whatWaits asks every computer what waits for the user there and says it, naming the ones that did not answer; false when the app is on its way out.
func (l *LiveState) whatWaits(ctx context.Context) (string, bool) {
	ctx, cancel := context.WithTimeout(ctx, spokenWait)
	defer cancel()
	s := l.app
	type computer struct {
		id, name string
		waits    []liveSession
		answered bool
	}
	var computers []*computer
	var words locales.Messages
	var now time.Time
	var r *BackgroundRefreshState
	if !l.onUI(ctx, func() {
		// The state is complete here. A question can come while the app starts.
		words, now, r = locales.For(s.Scope), s.Scope.WallTime(), s.Refresh
		active := s.ActiveHostID.GetUntracked()
		for _, h := range s.Hosts.GetUntracked() {
			if h.ID == active || h.listedInBackground() {
				computers = append(computers, &computer{id: h.ID, name: h.Name})
			}
		}
		s.checkConnections(false)
	}) {
		return "", false
	}
	if len(computers) == 0 {
		return words.SpokenNoComputer(), true
	}
	var wg sync.WaitGroup
	for _, c := range computers {
		wg.Go(func() {
			sessions, workspaces, ok := r.ask(ctx, c.id)
			c.answered = ok
			for _, a := range liveSessionsOf(c.id, workspaces, sessions, now) {
				if a.Kind.NeedsUser() && !a.Muted {
					c.waits = append(c.waits, a)
				}
			}
		})
	}
	wg.Wait()
	var waits []liveSession
	var silent []string
	for _, c := range computers {
		waits = append(waits, c.waits...)
		if !c.answered {
			silent = append(silent, c.name)
		}
	}
	return spokenAnswer(words, waits, silent, len(silent) == len(computers)), true
}

// spokenAnswer says what waits, the most urgent first. Nothing is said to wait only when a computer said so.
func spokenAnswer(words locales.Messages, waits []liveSession, silent []string, nobody bool) string {
	var said []string
	if len(waits) > 0 {
		sortLive(waits)
		names := make([]string, 0, spokenNames)
		for _, a := range waits[:min(len(waits), spokenNames)] {
			names = append(names, words.SpokenConversation(a.Title, liveStateWord(words, a.Kind)))
		}
		said = append(said, words.SpokenWaiting(len(waits)), strings.Join(names, "\n"))
	} else if !nobody {
		said = append(said, words.SpokenNothing())
	}
	if len(silent) > 0 {
		said = append(said, words.SpokenSilent(strings.Join(silent, ", ")))
	}
	return strings.Join(said, "\n")
}
