package state

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestJSONCodecParity(t *testing.T) {
	type payload struct {
		Title  string            `json:"title"`
		Items  []string          `json:"items"`
		Labels map[string]string `json:"labels,omitempty"`
		At     time.Time         `json:"at"`
	}
	in := payload{
		Title:  "Fix <router> & auth > v2",
		Items:  nil,
		Labels: map[string]string{"env": "prod"},
		At:     time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC),
	}

	// Default marshal parity (including HTML escaping & nil slice -> null).
	got, err := marshalJSON(in)
	if err != nil {
		t.Fatalf("marshalJSON: %v", err)
	}
	want, err := json.Marshal(in)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("marshalJSON = %s, want %s", got, want)
	}

	// No-HTML-escape marshal parity.
	gotNoEsc, err := marshalJSONNoEscapeHTML(in)
	if err != nil {
		t.Fatalf("marshalJSONNoEscapeHTML: %v", err)
	}
	var wantBuf bytes.Buffer
	enc := json.NewEncoder(&wantBuf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(in); err != nil {
		t.Fatalf("json.Encoder.Encode: %v", err)
	}
	if wantNoEsc := bytes.TrimSuffix(wantBuf.Bytes(), []byte("\n")); !bytes.Equal(gotNoEsc, wantNoEsc) {
		t.Fatalf("marshalJSONNoEscapeHTML = %s, want %s", gotNoEsc, wantNoEsc)
	}

	// Indented marshal parity.
	gotIndent, err := marshalIndentJSON(in)
	if err != nil {
		t.Fatalf("marshalIndentJSON: %v", err)
	}
	wantIndent, err := json.MarshalIndent(in, "", "  ")
	if err != nil {
		t.Fatalf("json.MarshalIndent: %v", err)
	}
	if !bytes.Equal(gotIndent, wantIndent) {
		t.Fatalf("marshalIndentJSON =\n%s\nwant:\n%s", gotIndent, wantIndent)
	}

	// Unmarshal & UnmarshalString parity (including case-insensitive field match).
	raw := `{"TITLE":"Fix <router> & auth > v2","items":[],"labels":{"env":"prod"},"at":"2026-12-30T10:00:00Z"}`
	var outBytes, outStr payload
	if err := unmarshalJSON([]byte(raw), &outBytes); err != nil {
		t.Fatalf("unmarshalJSON: %v", err)
	}
	if err := unmarshalJSONString(raw, &outStr); err != nil {
		t.Fatalf("unmarshalJSONString: %v", err)
	}
	if outBytes.Title != in.Title || outStr.Title != in.Title || outBytes.Items == nil || len(outBytes.Items) != 0 {
		t.Fatalf("unmarshal mismatch: bytes=%+v str=%+v", outBytes, outStr)
	}

	// decodeFirstJSON decodes first JSON object and ignores trailing content.
	var first payload
	if err := decodeFirstJSON(raw+"\nextra trailing log line\n", &first); err != nil {
		t.Fatalf("decodeFirstJSON: %v", err)
	}
	if first.Title != in.Title {
		t.Fatalf("decodeFirstJSON title = %q, want %q", first.Title, in.Title)
	}

	// conversationFile JSON export parity.
	snap := protocol.SessionSnapshot{ID: "se-1", Title: "Check <tags>"}
	rows := []protocol.TimelineRow{{SessionID: "se-1", Sequence: 1, Item: protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: "hello"}}}
	exported, err := conversationFile(snap, rows, ConversationJSON)
	if err != nil {
		t.Fatalf("conversationFile: %v", err)
	}
	var parsed protocol.ExportedConversation
	if err := unmarshalJSON(exported, &parsed); err != nil {
		t.Fatalf("unmarshal exported conversation: %v", err)
	}
	if parsed.Session.ID != "se-1" || len(parsed.Rows) != 1 || !strings.HasSuffix(string(exported), "\n") {
		t.Fatalf("unexpected exported conversation: %+v", parsed)
	}

	// decodeSavedHosts parity.
	hostsRaw := `[{"id":"h1","name":"One","url":"wss://one.example/ws"},{"id":"h2","name":"Two","url":"wss://two.example/ws"}]`
	if hosts := decodeSavedHosts(hostsRaw); len(hosts) != 2 || hosts[0].ID != "h1" || hosts[1].Name != "Two" {
		t.Fatalf("decodeSavedHosts = %+v", hosts)
	}
}
