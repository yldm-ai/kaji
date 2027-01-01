//go:build !js

package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/workspace/terminal"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func BenchmarkHandleHookActivityHTTP(b *testing.B) {
	d := newHandlerBenchDaemon(b)
	payload := []byte(`{"terminalId":"term-1","provider":"claude","event":"session.idle","state":"idle"}`)

	b.SetBytes(int64(len(payload)))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		req := httptest.NewRequest(http.MethodPost, "/api/hook-activity", bytes.NewReader(payload))
		req.RemoteAddr = "127.0.0.1:54321"
		rec := httptest.NewRecorder()
		d.handleHookActivity(rec, req)
		if rec.Code != http.StatusOK {
			b.Fatalf("status = %d", rec.Code)
		}
	}
}

func BenchmarkHandleTerminalActivityHTTP(b *testing.B) {
	d := newHandlerBenchDaemon(b)
	payload := []byte(`{"terminalId":"term-missing","token":"tok-123456","state":"busy"}`)

	b.SetBytes(int64(len(payload)))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		req := httptest.NewRequest(http.MethodPost, terminalActivityPath, bytes.NewReader(payload))
		req.RemoteAddr = "127.0.0.1:54321"
		rec := httptest.NewRecorder()
		d.handleTerminalActivity(rec, req)
		if rec.Code != http.StatusBadRequest {
			b.Fatalf("status = %d", rec.Code)
		}
	}
}

func BenchmarkKnowledgeRPCHandler(b *testing.B) {
	d := newHandlerBenchDaemon(b)
	v0 := 0
	saved, err := d.store.SetKnowledge(protocol.KnowledgeEntry{
		Kind:    protocol.KnowledgeKindRule,
		Scope:   protocol.KnowledgeScopeGlobal,
		Key:     "perf-rule-1",
		Title:   "Use jsonv2 on wire",
		Summary: "Decode wire JSON via unmarshalWireJSON",
		Body:    "Detailed rule body",
		Tags:    []string{"perf", "wire"},
	}, &v0)
	if err != nil {
		b.Fatal(err)
	}
	client := newIdleClient("bench-know")
	client.applyAdmission(ownerAdmission(), protocol.Envelope{})
	listReq := protocol.SessionMessage{
		Type:      protocol.MsgKnowledgeListReq,
		RequestID: "r-list",
		Data:      json.RawMessage(`{"kind":"rule","tag":"perf"}`),
	}
	getReq := protocol.SessionMessage{
		Type:      protocol.MsgKnowledgeGetReq,
		RequestID: "r-get",
		Data:      json.RawMessage(`{"id":"` + saved.ID + `"}`),
	}

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		d.handleKnowledgeRPC(client, listReq)
		<-client.sendCh
		d.handleKnowledgeRPC(client, getReq)
		<-client.sendCh
	}
}

func TestServerHTTPHookAndTerminalActivityParity(t *testing.T) {
	d := newPass7TestDaemon(t)
	d.terminals = terminal.NewManager(nil)
	t.Cleanup(func() { d.terminals.CloseAll() })

	// 1. handleHookActivity valid JSON -> 200 {"ok":true}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/hook-activity", strings.NewReader(`{"terminalId":"t1","provider":"claude","event":"stop","state":"idle"}`))
	d.handleHookActivity(rec, req)
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"ok":true}` {
		t.Fatalf("hook valid: code=%d body=%q", rec.Code, rec.Body.String())
	}

	// 2. handleHookActivity invalid JSON -> 400
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/hook-activity", strings.NewReader(`{broken`))
	d.handleHookActivity(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("hook invalid: code=%d", rec.Code)
	}

	// 3. handleTerminalActivity rejects oversized (>4096 bytes) body -> 400
	oversized := `{"terminalId":"t1","token":"` + strings.Repeat("a", 4100) + `","state":"busy"}`
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "http://127.0.0.1"+terminalActivityPath, strings.NewReader(oversized))
	req.RemoteAddr = "127.0.0.1:12345"
	req.Host = "127.0.0.1:6767"
	d.handleTerminalActivity(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("terminal oversized: code=%d", rec.Code)
	}

	// 4. handleTerminalActivity rejects non-loopback -> 403
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, terminalActivityPath, strings.NewReader(`{"terminalId":"t1","token":"tok","state":"busy"}`))
	req.RemoteAddr = "192.168.1.5:12345"
	d.handleTerminalActivity(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("terminal non-loopback: code=%d", rec.Code)
	}
}
