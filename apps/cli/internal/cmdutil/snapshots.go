//go:build !js

package cmdutil

import (
	"sync/atomic"

	jsonv2 "github.com/go-json-experiment/json"
	jsonv1 "github.com/go-json-experiment/json/v1"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Snapshots hands the events of one type, each the whole state of a thing such as a move, to a command that may be slower than they come. When too many wait, the oldest gives way, so the last state always arrives.
type Snapshots[T any] struct {
	C    chan T
	typ  string
	id   func(T) string
	only atomic.Pointer[string]
}

// NewSnapshots takes the events of type typ, whose thing has the ID that id returns.
func NewSnapshots[T any](typ string, id func(T) string) *Snapshots[T] {
	return &Snapshots[T]{C: make(chan T, 64), typ: typ, id: id}
}

// Only leaves out the events of other things from now on, so that they cannot push out those of this one. Some may wait in C already.
func (s *Snapshots[T]) Only(id string) { s.only.Store(&id) }

// OnEvent is the handler for client.EventHandlers. It never waits for the command.
func (s *Snapshots[T]) OnEvent(sm protocol.SessionMessage) {
	if sm.Type != s.typ {
		return
	}
	var snap T
	if jsonv2.Unmarshal(sm.Data, &snap, jsonv1.DefaultOptionsV1()) != nil {
		return
	}
	if only := s.only.Load(); only != nil && s.id(snap) != *only {
		return
	}
	for {
		select {
		case s.C <- snap:
			return
		default:
		}
		select {
		case <-s.C:
		default:
		}
	}
}
