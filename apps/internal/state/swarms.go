package state

import (
	"context"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// swarmRefresh is how often a view that shows what a swarm used reads it again: money and time grow without an event.
const swarmRefresh = 5 * time.Second

// SwarmsOf are the swarms at work that session sessionID started, oldest first (tracked).
func (s *AppState) SwarmsOf(sessionID string) []protocol.SwarmInfo {
	var out []protocol.SwarmInfo
	for _, sw := range s.Swarms.Get() {
		if sw.CallerSessionID == sessionID {
			out = append(out, sw)
		}
	}
	return out
}

// CanEndSwarms reports whether the connected daemon ends a swarm as a whole (tracked).
func (s *AppState) CanEndSwarms() bool { return s.ServerInfo.Get().Features.SwarmEnd }

// refreshSwarms reads the swarms at work again. While one read is under way, more calls end in one read after it. Runs on the UI goroutine.
func (s *AppState) refreshSwarms() {
	cl := s.Client()
	if cl == nil || !cl.ServerInfo().Features.SwarmStatus {
		return
	}
	if s.swarmsReading {
		s.swarmsStale = true
		return
	}
	s.swarmsReading = true
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		swarms, err := cl.SwarmStatus(ctx)
		s.Scope.Post(func() {
			s.swarmsReading = false
			// After an error the list stays as it is, until the next event or look.
			if err == nil && s.Client() == cl {
				s.Swarms.Set(swarms)
			}
			if s.swarmsStale || s.Client() != cl {
				s.swarmsStale = false
				s.refreshSwarms()
			}
		})
	}()
}

// FollowSwarms keeps what the swarms used up to date while cx lives.
func (s *AppState) FollowSwarms(cx *core.Scope) {
	var tick func()
	tick = func() {
		s.refreshSwarms()
		cx.AfterFunc(swarmRefresh, tick)
	}
	tick()
}

// TellSwarm gives a worker of a swarm, or all of them, a message of the user and calls done with whether it is on its way.
func (s *AppState) TellSwarm(swarmID, to, text string, done func(sent bool)) {
	cl := s.askedClient()
	if cl == nil {
		done(false)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		res, err := cl.TellSwarm(ctx, swarmID, []string{to}, text)
		s.Scope.Post(func() {
			s.refreshSwarms()
			if err != nil {
				s.NotifyError(err.Error())
				done(false)
				return
			}
			if len(res.Missed) > 0 {
				s.NotifyError(strings.Join(res.Missed, "\n"))
			}
			done(true)
		})
	}()
}

// EndSwarm ends a swarm: its waiting tasks are dropped and its workers stopped, which its budget then says until it is over.
func (s *AppState) EndSwarm(swarmID string) {
	cl := s.askedClient()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		err := cl.EndSwarm(ctx, swarmID)
		s.Scope.Post(func() {
			s.refreshSwarms()
			if err != nil {
				s.NotifyError(err.Error())
			}
		})
	}()
}
