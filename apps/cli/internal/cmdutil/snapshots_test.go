//go:build !js

package cmdutil

import (
	"encoding/json"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestSnapshotsKeepTheLastState(t *testing.T) {
	s := NewSnapshots(protocol.MsgSessionMoveProgress, func(m protocol.SessionMoveSnapshot) string { return m.ID })
	send := func(typ, id, phase string) {
		t.Helper()
		data, err := json.Marshal(protocol.SessionMoveSnapshot{ID: id, Phase: phase})
		if err != nil {
			t.Fatal(err)
		}
		s.OnEvent(protocol.SessionMessage{Type: typ, Data: data})
	}
	fill := func(id string) {
		for range 3 * cap(s.C) {
			send(protocol.MsgSessionMoveProgress, id, protocol.SessionMoveSending)
		}
	}
	fill("mine")
	s.Only("mine")
	send(protocol.MsgSessionMoveProgress, "mine", protocol.SessionMoveDone)
	fill("other")
	send(protocol.MsgMirrorChanged, "mine", protocol.SessionMoveFailed)
	var last protocol.SessionMoveSnapshot
	for len(s.C) > 0 {
		last = <-s.C
	}
	if last.ID != "mine" || last.Phase != protocol.SessionMoveDone {
		t.Fatalf("the last state was lost: %+v", last)
	}
}
