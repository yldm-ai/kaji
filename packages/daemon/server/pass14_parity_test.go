//go:build !js

package server

import (
	"bytes"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestPass14InboundEnvelopeWireSinglePassParity(t *testing.T) {
	ts := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name      string
		raw       string
		allowHB   bool
		allowRD   bool
		wantHB    bool
		wantRD    bool
		wantErr   bool
		wantFocus string
		wantX     float64
	}{
		{
			name:      "heartbeat_single_pass",
			raw:       `{"type":"session","payload":{"type":"client_heartbeat","requestId":"hb-1","data":{"deviceType":"desktop","focusedSessionId":"se-42","appVisible":true,"lastActivityAt":"2026-12-29T12:00:00Z"}}}`,
			allowHB:   true,
			wantHB:    true,
			wantFocus: "se-42",
		},
		{
			name:    "heartbeat_disallowed_keeps_raw_data",
			raw:     `{"type":"session","payload":{"type":"client_heartbeat","requestId":"hb-2","data":{"appVisible":"not-a-bool"}}}`,
			allowHB: false,
			wantHB:  false,
		},
		{
			name:    "heartbeat_reordered_data_before_type",
			raw:     `{"type":"session","payload":{"data":{"focusedSessionId":"se-9","appVisible":true},"type":"client_heartbeat"}}`,
			allowHB: true,
			wantHB:  false,
		},
		{
			name:    "heartbeat_duplicate_type_after_data_falls_back_cleanly",
			raw:     `{"type":"session","payload":{"type":"client_heartbeat","data":{"foo":"bar"},"type":"project.list.request"}}`,
			allowHB: true,
			wantHB:  false,
		},
		{
			name:    "remote_desktop_input_single_pass",
			raw:     `{"type":"session","payload":{"type":"remote_desktop.input","data":{"streamId":7,"kind":"move","x":0.4512,"y":0.7834}}}`,
			allowRD: true,
			wantRD:  true,
			wantX:   0.4512,
		},
		{
			name:    "trailing_garbage_rejected",
			raw:     `{"type":"session","payload":{"type":"client_heartbeat","data":{}}} trailing`,
			allowHB: true,
			wantErr: true,
		},
		{
			name:      "reordered_outer_payload_before_type",
			raw:       `{"payload":{"type":"client_heartbeat","data":{"focusedSessionId":"se-77","appVisible":true}},"type":"session"}`,
			allowHB:   true,
			wantHB:    true,
			wantFocus: "se-77",
		},
	}

	w := newInboundEnvelopeWire()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := w.decode([]byte(tc.raw), tc.allowHB, tc.allowRD)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if w.session.hasHB != tc.wantHB {
				t.Fatalf("hasHB = %v, want %v", w.session.hasHB, tc.wantHB)
			}
			if w.session.hasRD != tc.wantRD {
				t.Fatalf("hasRD = %v, want %v", w.session.hasRD, tc.wantRD)
			}
			if tc.wantHB {
				if w.session.hb.FocusedSessionID != tc.wantFocus {
					t.Fatalf("FocusedSessionID = %q, want %q", w.session.hb.FocusedSessionID, tc.wantFocus)
				}
				if tc.name == "heartbeat_single_pass" && !w.session.hb.LastActivityAt.Equal(ts) {
					t.Fatalf("LastActivityAt = %v, want %v", w.session.hb.LastActivityAt, ts)
				}
			}
			if tc.wantRD {
				if w.session.rdInput.StreamID != 7 || w.session.rdInput.X != tc.wantX {
					t.Fatalf("rdInput = %+v", w.session.rdInput)
				}
			}
			if tc.name == "heartbeat_duplicate_type_after_data_falls_back_cleanly" {
				if w.session.Type != protocol.MsgProjectListReq || string(w.session.rawData) != `{"foo":"bar"}` {
					t.Fatalf("duplicate type fallback mismatch: type=%q data=%s", w.session.Type, w.session.rawData)
				}
			}
		})
	}
}

func TestPass14PermissionsCachedListParity(t *testing.T) {
	masks := []sessionPermissions{
		0,
		newSessionPermissions(protocol.AllDaemonPermissions),
		readOnlyPermissions,
		newSessionPermissions([]protocol.DaemonPermission{protocol.PermDaemonRead}),
		newSessionPermissions([]protocol.DaemonPermission{protocol.PermWorkspaceWrite, protocol.PermHubExecute}),
	}
	for _, m := range masks {
		got := m.cachedList()
		want := m.list()
		if !slices.Equal(got, want) {
			t.Fatalf("mask %#x: cachedList=%v want=%v", uint32(m), got, want)
		}
		if (got == nil) != (want == nil) {
			t.Fatalf("mask %#x: nil mismatch got=%v want=%v", uint32(m), got == nil, want == nil)
		}
	}
}

func TestPass14HotTypedWireMarshalParity(t *testing.T) {
	now := time.Date(2026, 12, 29, 10, 15, 30, 123456000, time.UTC)
	ws := samplePass10Workspace(now)
	proj := samplePass10Project(now)
	st := sampleBenchCheckoutStatus(now)
	snap := sampleRichSessionSnapshot(now)
	ti := protocol.TerminalInfo{
		ID: "t-1", WorkspaceID: "ws-1", Title: `bash <1>&"2"`, Cwd: "/repo", Shell: "/bin/zsh",
		Rows: 40, Cols: 120, Slot: 1, Active: true, CreatedAt: now,
	}
	fu := protocol.FileUpdatePayload{
		SubscriptionID: "sub-1",
		Version:        protocol.FileVersion{Status: protocol.FileVersionReady, Cwd: "/repo", Path: "a.go", Size: 10},
	}
	uh := protocol.UsageHistory{
		Rows:  []protocol.UsageHistoryRow{{Start: now, Provider: "claude", Model: "opus", Turns: 3, CostUSD: 0.25}},
		Since: &now,
	}
	ev := protocol.SessionStreamEvent{SessionID: "se-1", Type: protocol.StreamTimeline, Delta: `hi <tag> & "q"`, Timestamp: now}

	values := []struct {
		name string
		val  any
	}{
		{"workspace", ws},
		{"project", proj},
		{"checkout_status", st},
		{"checkout_status_event", protocol.CheckoutStatusEvent{Cwd: st.Cwd, Status: st}},
		{"session_snapshot", snap},
		{"stream_event", ev},
		{"terminal_info", ti},
		{"file_update", fu},
		{"usage_history", uh},
		{"raw_nonempty", json.RawMessage(`{"ok":true}`)},
		{"raw_empty", json.RawMessage(nil)},
		{"nil", nil},
	}
	for _, tc := range values {
		t.Run("event/"+tc.name, func(t *testing.T) {
			got, err := marshalSessionEvent("test.event", tc.val)
			if err != nil {
				t.Fatal(err)
			}
			raw, err := protocol.MarshalSessionPayload(tc.val)
			if err != nil {
				t.Fatal(err)
			}
			smBytes, err := json.Marshal(protocol.SessionMessage{Type: "test.event", Data: raw})
			if err != nil {
				t.Fatal(err)
			}
			want, err := json.Marshal(protocol.Envelope{Type: protocol.EnvelopeSession, Payload: smBytes})
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("mismatch:\n got: %s\nwant: %s", got, want)
			}
		})
	}
}
