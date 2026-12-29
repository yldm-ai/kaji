package client

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"testing"

	"github.com/coder/websocket"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func BenchmarkDispatchRoute_Text(b *testing.B) {
	payload := `{"type":"session","payload":{"type":"session_stream","data":{"sessionId":"se-1","delta":"token chunk\n\"quoted\""}}}`
	raw, err := json.Marshal(protocol.HostRouteFrame{
		RouteID: "route-1",
		Text:    payload,
	})
	if err != nil {
		b.Fatal(err)
	}
	cl := New(Options{ClientID: "bench-route"}, EventHandlers{})
	rt := &RouteTransport{parent: cl, routeID: "route-1", in: make(chan routeFrame, 16), done: make(chan struct{})}
	cl.routes = map[string]*RouteTransport{"route-1": rt}
	sm := protocol.SessionMessage{Type: protocol.MsgHubRouteFrame, Data: raw}

	b.SetBytes(int64(len(raw)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		cl.dispatchRoute(sm)
		f := <-rt.in
		if f.typ != websocket.MessageText || len(f.data) != len(payload) {
			b.Fatalf("unexpected frame: typ=%v len=%d", f.typ, len(f.data))
		}
	}
}

func BenchmarkDispatchRoute_Binary4KB(b *testing.B) {
	bin := bytes.Repeat([]byte("0123456789abcdef"), 256)
	raw := []byte(`{"routeId":"route-1","binary":"` + base64.StdEncoding.EncodeToString(bin) + `","isBinary":true}`)
	cl := New(Options{ClientID: "bench-route"}, EventHandlers{})
	rt := &RouteTransport{parent: cl, routeID: "route-1", in: make(chan routeFrame, 16), done: make(chan struct{})}
	cl.routes = map[string]*RouteTransport{"route-1": rt}
	sm := protocol.SessionMessage{Type: protocol.MsgHubRouteFrame, Data: raw}

	b.SetBytes(int64(len(bin)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		cl.dispatchRoute(sm)
		f := <-rt.in
		if f.typ != websocket.MessageBinary || len(f.data) != len(bin) {
			b.Fatalf("unexpected frame: typ=%v len=%d", f.typ, len(f.data))
		}
	}
}

func TestParseFastRouteFrameParity(t *testing.T) {
	bin := bytes.Repeat([]byte{0x01, 0xfe, 0x42, 0x99}, 64)
	cases := []protocol.HostRouteFrame{
		{RouteID: "r1", Text: `plain text`},
		{RouteID: "r2", Text: "line1\n\t\"quoted\" \\slash/ \b\f\r end"},
		{RouteID: "r3", Binary: bin, IsBin: true},
		{RouteID: "r4", IsBin: true},
		{RouteID: "r5"},
		{RouteID: "r6", Text: "<script>alert(1)</script>"},
	}
	for i, tc := range cases {
		raw, err := json.Marshal(tc)
		if err != nil {
			t.Fatal(err)
		}
		var got protocol.HostRouteFrame
		if err := jsonUnmarshal(raw, &got); err != nil {
			t.Fatalf("case %d: jsonUnmarshal failed: %v", i, err)
		}
		if got.RouteID != tc.RouteID || got.IsBin != tc.IsBin {
			t.Fatalf("case %d header mismatch: got (%q, %v) want (%q, %v)", i, got.RouteID, got.IsBin, tc.RouteID, tc.IsBin)
		}
		if tc.IsBin {
			if !bytes.Equal(got.Binary, tc.Binary) {
				t.Fatalf("case %d binary mismatch", i)
			}
		} else if got.Text != tc.Text {
			t.Fatalf("case %d text mismatch: got %q want %q", i, got.Text, tc.Text)
		}
	}
	var esc protocol.HostRouteFrame
	if err := jsonUnmarshal([]byte(`{"routeId":"r1","text":"\u003cscript\u003e"}`), &esc); err != nil {
		t.Fatalf("unicode escape decode failed: %v", err)
	}
	if esc.RouteID != "r1" || esc.Text != "<script>" {
		t.Fatalf("unicode escape mismatch: %+v", esc)
	}
}
