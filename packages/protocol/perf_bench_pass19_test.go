package protocol

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func parseMachineStatusRefV1(raw json.RawMessage) (MachineStatus, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return MachineStatus{}, err
	}
	var out MachineStatus
	decode := func(key string, dst any) {
		if v, ok := fields[key]; ok {
			_ = json.Unmarshal(v, dst)
		}
	}
	decode("cores", &out.Cores)
	decode("cpuBusyPercent", &out.CPUBusyPercent)
	decode("cpuStolenPercent", &out.CPUStolenPercent)
	decode("load1", &out.Load1)
	decode("memoryTotal", &out.MemoryTotal)
	decode("memoryAvailable", &out.MemoryAvailable)
	decode("onBattery", &out.OnBattery)
	decode("idleSeconds", &out.IdleSeconds)
	decode("runningSessions", &out.RunningSessions)
	decode("collectedAt", &out.CollectedAt)
	if v, ok := fields["disks"]; ok {
		var disks []json.RawMessage
		if json.Unmarshal(v, &disks) == nil {
			for _, d := range disks {
				var ds DiskStatus
				if json.Unmarshal(d, &ds) == nil {
					out.Disks = append(out.Disks, ds)
				}
			}
		}
	}
	return out, nil
}

func TestPass19ParseMachineStatusParity(t *testing.T) {
	cases := []struct {
		name string
		raw  string
	}{
		{
			name: "full",
			raw:  `{"cores":16,"cpuBusyPercent":37.5,"cpuStolenPercent":1.25,"load1":2.4,"memoryTotal":34359738368,"memoryAvailable":17179869184,"onBattery":false,"idleSeconds":42,"runningSessions":3,"collectedAt":"2026-12-30T05:00:00Z","disks":[{"role":"home","path":"/Users/dev","free":100000000,"total":500000000},{"role":"workspaces","path":"/Volumes/Work","free":200000000,"total":1000000000}]}`,
		},
		{
			name: "nulls_and_unknown_fields",
			raw:  `{"cores":8,"cpuBusyPercent":null,"load1":null,"memoryTotal":null,"onBattery":true,"futureObj":{"a":[1,2,3]},"futureStr":"ok","disks":[]}`,
		},
		{
			name: "mixed_valid_and_invalid_disks",
			raw:  `{"cores":4,"disks":[{"role":"home","path":"/","free":10,"total":20},"bad",123,null,{"role":"workspaces","path":"/w","free":5,"total":50}]}`,
		},
		{
			name: "escaped_keys",
			raw:  `{"\u0063ores":6,"running\u0053essions":2}`,
		},
		{name: "empty_object", raw: `{}`},
		{name: "null_value", raw: `null`},
		{name: "array_error", raw: `[]`},
		{name: "number_error", raw: `42`},
		{name: "invalid_json", raw: `{"cores":`},
		{name: "trailing_garbage", raw: `{"cores":4} junk`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			want, wantErr := parseMachineStatusRefV1(json.RawMessage(tc.raw))
			got, gotErr := ParseMachineStatus(json.RawMessage(tc.raw))
			if (gotErr != nil) != (wantErr != nil) {
				t.Fatalf("err mismatch: got=%v want=%v", gotErr, wantErr)
			}
			if wantErr == nil && !reflect.DeepEqual(got, want) {
				t.Fatalf("mismatch:\n got=%+v\nwant=%+v", got, want)
			}
		})
	}

	// Verify documented contract: unexpected field types become nil/zero without failing valid sibling fields.
	t.Run("wrong_types_become_nil", func(t *testing.T) {
		raw := json.RawMessage(`{"cores":"eight","cpuBusyPercent":"high","cpuStolenPercent":{},"load1":[],"memoryTotal":-1,"memoryAvailable":"big","onBattery":"yes","idleSeconds":1.5,"runningSessions":2.5,"collectedAt":12345,"disks":"none"}`)
		got, err := ParseMachineStatus(raw)
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if !reflect.DeepEqual(got, MachineStatus{}) {
			t.Fatalf("got %+v, want zero MachineStatus with nil pointers", got)
		}
	})
	t.Run("duplicate_key_second_invalid", func(t *testing.T) {
		raw := json.RawMessage(`{"cores":12,"cores":"bad","load1":1.5,"load1":"oops","onBattery":true,"onBattery":null,"runningSessions":4}`)
		got, err := ParseMachineStatus(raw)
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if got.Cores != 0 || got.Load1 != nil || got.OnBattery != nil || got.RunningSessions != 4 {
			t.Fatalf("got %+v, want Cores=0 Load1=nil OnBattery=nil RunningSessions=4", got)
		}
	})
}

func TestPass19DoneStampParity(t *testing.T) {
	cases := []map[string]DonePosition{
		nil,
		{},
		{"a": {Epoch: 1, Sequence: 2, Status: SessionStatusIdle, Failure: "<script>&\"'"}},
		{
			"z": {Epoch: 3, Sequence: 99, Status: SessionStatusError, Failure: "boom"},
			"a": {Epoch: 1, Sequence: 1, Status: SessionStatusIdle},
			"m": {Epoch: 2, Sequence: 50, Status: SessionStatusIdle, Failure: "ok > 0"},
		},
	}
	for i, m := range cases {
		raw, _ := json.Marshal(m)
		sum := sha256.Sum256(raw)
		want := hex.EncodeToString(sum[:])
		if got := DoneStamp(m); got != want {
			t.Fatalf("case %d: got %s, want %s", i, got, want)
		}
	}
}

func TestPass19JSONCodecsParity(t *testing.T) {
	// SessionIDList
	for _, raw := range []string{`"se-1"`, `""`, `null`, `["se-1","se-2"]`, `[]`, `123`} {
		var got SessionIDList
		err := json.Unmarshal([]byte(raw), &got)
		switch raw {
		case `"se-1"`:
			if err != nil || !reflect.DeepEqual(got, SessionIDList{"se-1"}) {
				t.Fatalf("SessionIDList(%s) = %v, %v", raw, got, err)
			}
		case `""`, `null`:
			if err != nil || got != nil {
				t.Fatalf("SessionIDList(%s) = %v, %v", raw, got, err)
			}
		case `["se-1","se-2"]`:
			if err != nil || !reflect.DeepEqual(got, SessionIDList{"se-1", "se-2"}) {
				t.Fatalf("SessionIDList(%s) = %v, %v", raw, got, err)
			}
		case `[]`:
			if err != nil || len(got) != 0 {
				t.Fatalf("SessionIDList(%s) = %v, %v", raw, got, err)
			}
		case `123`:
			if err == nil {
				t.Fatalf("SessionIDList(%s) expected error", raw)
			}
		}
	}

	// WorkflowTransition & WorkflowGateChoice
	var tr WorkflowTransition
	if err := json.Unmarshal([]byte(`"succeeded"`), &tr); err != nil || tr.Terminal != WorkflowTerminalDone {
		t.Fatalf("WorkflowTransition string: %+v %v", tr, err)
	}
	if err := json.Unmarshal([]byte(`{"next":"review","reason":"ok","outputs":{"a":"b"}}`), &tr); err != nil || tr.Next != "review" || tr.Outputs["a"] != "b" {
		t.Fatalf("WorkflowTransition object: %+v %v", tr, err)
	}
	var gc WorkflowGateChoice
	if err := json.Unmarshal([]byte(`"approve"`), &gc); err != nil || gc.ID != "approve" || gc.Label != "approve" {
		t.Fatalf("WorkflowGateChoice string: %+v %v", gc, err)
	}
	if err := json.Unmarshal([]byte(`{"id":"deny","label":"Deny","description":"reject"}`), &gc); err != nil || gc.ID != "deny" || gc.Description != "reject" {
		t.Fatalf("WorkflowGateChoice object: %+v %v", gc, err)
	}

	// BoundTimelineItem fallback preserves large integers and bounds oversized RawInput.
	longVal := strings.Repeat("a", 80*1024)
	item := TimelineItem{
		Type:       TimelineToolCall,
		ID:         "tc-fallback",
		CallID:     "call-fallback",
		ToolName:   "Custom",
		ToolStatus: ToolCallCompleted,
		Detail: &ToolCallDetail{
			Type:     ToolDetailUnknown,
			RawInput: map[string]any{"big": longVal, "id": int64(9007199254740993)},
		},
		PluginData: map[string]any{"seq": int64(123456789012345678)},
	}
	bounded := BoundTimelineItem(item)
	if bounded.Detail == nil {
		t.Fatal("expected detail")
	}
	if s, _ := bounded.Detail.RawInput["big"].(string); !strings.Contains(s, "…[truncated ") {
		t.Fatalf("expected truncated RawInput, got len %d", len(s))
	}
}

func samplePass19RemoteDesktopFrame() (RemoteDesktopFrameHeader, [][]byte) {
	hdr := RemoteDesktopFrameHeader{
		Seq:     1024,
		Width:   2560,
		Height:  1440,
		CursorX: 840,
		CursorY: 420,
		Rects: []RemoteDesktopRect{
			{X: 0, Y: 0, W: 640, H: 360},
			{X: 640, Y: 0, W: 640, H: 360},
			{X: 0, Y: 360, W: 640, H: 360},
			{X: 1280, Y: 720, W: 320, H: 240},
		},
	}
	jpegs := [][]byte{
		bytes.Repeat([]byte{0xff, 0xd8, 0xaa, 0xbb}, 256),
		bytes.Repeat([]byte{0xff, 0xd8, 0xcc, 0xdd}, 256),
		bytes.Repeat([]byte{0xff, 0xd8, 0xee, 0xff}, 128),
		bytes.Repeat([]byte{0xff, 0xd8, 0x11, 0x22}, 128),
	}
	return hdr, jpegs
}

func BenchmarkPass19RemoteDesktopFrame_Encode(b *testing.B) {
	hdr, jpegs := samplePass19RemoteDesktopFrame()
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		out, err := EncodeRemoteDesktopFrame(7, hdr, jpegs)
		if err != nil || len(out) == 0 {
			b.Fatalf("encode failed: %v", err)
		}
	}
}

func BenchmarkPass19RemoteDesktopFrame_Decode(b *testing.B) {
	hdr, jpegs := samplePass19RemoteDesktopFrame()
	raw, err := EncodeRemoteDesktopFrame(7, hdr, jpegs)
	if err != nil {
		b.Fatal(err)
	}
	b.SetBytes(int64(len(raw)))
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		f, err := DecodeRemoteDesktopFrame(raw)
		if err != nil || len(f.JPEGs) != 4 {
			b.Fatalf("decode failed: %v", err)
		}
	}
}

func BenchmarkPass19ParseMachineStatus(b *testing.B) {
	raw := json.RawMessage(`{"cores":16,"cpuBusyPercent":37.5,"cpuStolenPercent":1.25,"load1":2.4,"memoryTotal":34359738368,"memoryAvailable":17179869184,"onBattery":false,"idleSeconds":42,"runningSessions":3,"collectedAt":"2026-12-30T05:00:00Z","disks":[{"role":"home","path":"/Users/dev","free":100000000,"total":500000000},{"role":"workspaces","path":"/Volumes/Work","free":200000000,"total":1000000000}]}`)
	b.SetBytes(int64(len(raw)))
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		st, err := ParseMachineStatus(raw)
		if err != nil || st.Cores != 16 || len(st.Disks) != 2 {
			b.Fatalf("ParseMachineStatus failed: %+v %v", st, err)
		}
	}
}

func BenchmarkPass19TerminalResize_RoundTrip(b *testing.B) {
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		raw, err := EncodeTerminalResize(2, 48, 160, "update")
		if err != nil {
			b.Fatal(err)
		}
		p, err := DecodeTerminalResize(raw[2:])
		if err != nil || p.Cols != 160 {
			b.Fatalf("decode failed: %+v %v", p, err)
		}
	}
}

func BenchmarkPass19ParseNotificationPreferences(b *testing.B) {
	raw := []byte(`{"enabled":true,"events":{"sessionPermission":true,"sessionError":true,"sessionFinished":false,"terminalNeedsInput":true,"terminalFinished":false},"plugins":{"enabled":true,"muted":["plugin-b","plugin-a"]},"sound":"chime","volume":0.75,"mutedAllowUrgent":true}`)
	b.SetBytes(int64(len(raw)))
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		p := ParseNotificationPreferences(raw)
		if !p.Enabled || p.Sound != "chime" {
			b.Fatalf("unexpected prefs: %+v", p)
		}
	}
}

func BenchmarkPass19DoneStamp(b *testing.B) {
	sessions := map[string]DonePosition{
		"se-1": {Epoch: 1, Sequence: 42, Status: SessionStatusIdle},
		"se-2": {Epoch: 2, Sequence: 108, Status: SessionStatusIdle},
		"se-3": {Epoch: 1, Sequence: 19, Status: SessionStatusError, Failure: "timeout"},
		"se-4": {Epoch: 3, Sequence: 77, Status: SessionStatusIdle},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if s := DoneStamp(sessions); len(s) != 64 {
			b.Fatalf("unexpected stamp: %q", s)
		}
	}
}

func BenchmarkPass19SessionIDList_Array(b *testing.B) {
	raw := []byte(`["se-1","se-2","se-3","se-4"]`)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		var list SessionIDList
		if err := list.UnmarshalJSON(raw); err != nil || len(list) != 4 {
			b.Fatalf("failed: %v %v", list, err)
		}
	}
}

func BenchmarkPass19WorkflowTransition_Object(b *testing.B) {
	raw := []byte(`{"next":"verify","reason":"tests passed","outputs":{"sha":"abcdef123456"}}`)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		var tr WorkflowTransition
		if err := tr.UnmarshalJSON(raw); err != nil || tr.Next != "verify" {
			b.Fatalf("failed: %+v %v", tr, err)
		}
	}
}

func BenchmarkPass19BoundTimelineItem_Fallback(b *testing.B) {
	item := TimelineItem{
		Type:       TimelineToolCall,
		ID:         "tc-fallback",
		CallID:     "call-fallback",
		ToolName:   "Custom",
		ToolStatus: ToolCallCompleted,
		Detail: &ToolCallDetail{
			Type:     ToolDetailUnknown,
			Command:  "custom-op",
			RawInput: map[string]any{"payload": strings.Repeat("x", 80*1024), "count": 42},
		},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		got := BoundTimelineItem(item)
		if got.Detail == nil {
			b.Fatal("nil detail")
		}
	}
}
