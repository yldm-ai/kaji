//go:build !js

package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// More events than a command keeps can wait for it, as they do here before it knows what it started. The last one says how it ended.
func TestMoveAndMirrorEndWhenTheirEventsPileUp(t *testing.T) {
	pile := func(typ string, step, last any) []protocol.SessionMessage {
		t.Helper()
		var out []protocol.SessionMessage
		for range 200 {
			out = append(out, protocol.SessionMessage{Type: typ})
		}
		for i := range out {
			v := step
			if i == len(out)-1 {
				v = last
			}
			data, err := json.Marshal(v)
			if err != nil {
				t.Fatal(err)
			}
			out[i].Data = data
		}
		return out
	}

	sending := protocol.SessionMoveSnapshot{ID: "mv-1", HostName: "studio", Phase: protocol.SessionMoveSending, TotalBytes: 10}
	done := sending
	done.Phase, done.Result = protocol.SessionMoveDone, &protocol.SessionImportResult{SessionID: "se-there"}
	addr := startScriptedDaemon(t, "", map[string]any{
		protocol.MsgFetchSessionReq:        protocol.SessionSnapshot{ID: "se-1"},
		protocol.MsgSessionMoveEstimateReq: protocol.SessionMoveEstimate{SessionID: "se-1", HostName: "studio"},
		protocol.MsgSessionMoveStartReq:    eventsFirst{pile(protocol.MsgSessionMoveProgress, sending, done), sending},
	})
	if out, err := runCLI(t, "--host", addr, "-o", "json", "session", "move", "se-1", "--to", "studio"); err != nil || !strings.Contains(out, "se-there") {
		t.Errorf("session move: %v\n%s", err, out)
	}

	preparing := protocol.MirrorSnapshot{ID: "mi-1", SourceHostName: "studio", Mode: protocol.MirrorModeOnce, State: protocol.MirrorSyncing}
	applied := preparing
	applied.State = protocol.MirrorApplied
	addr = startScriptedDaemon(t, "", map[string]any{
		protocol.MsgMirrorStartReq: eventsFirst{pile(protocol.MsgMirrorChanged, preparing, applied), preparing},
	})
	if out, err := runCLI(t, "--host", addr, "-o", "json", "mirror", "se-1", t.TempDir(), "--apply"); err != nil || !strings.Contains(out, protocol.MirrorApplied) {
		t.Errorf("mirror --apply: %v\n%s", err, out)
	}
}
